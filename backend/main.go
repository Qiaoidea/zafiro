// JP-only adapter. The public socket can return typed status, never MCP commands.
package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/bcrypt"
	"io"
	"log"
	"net/http"
	"os"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type fields = map[string]any
type status struct {
	Model  string `json:"model"`
	SDK    int    `json:"sdk"`
	Uptime int64  `json:"uptimeMs"`
}
type device struct {
	ready   atomic.Bool
	seen    atomic.Int64
	ws      *websocket.Conn
	mu      sync.Mutex
	replies chan status
	done    chan struct{}
}

var devices sync.Map
var validID = regexp.MustCompile("^[a-z0-9_]{1,24}$")
var admin string
var client = &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func register(id string, on bool) error {
	name := "zafiro-" + strings.ReplaceAll(id, "_", "-")
	method, path := "DELETE", "/delete?name="+name
	var body []byte
	if on {
		method, path = "POST", "/deploy"
		body, _ = json.Marshal(fields{"mcpServers": fields{name: fields{"url": "http://127.0.0.1:18792/mcp/" + id, "gateway_protocol": "streamhttp"}}})
	}
	req, _ := http.NewRequest(method, "http://127.0.0.1:8091"+path, bytes.NewReader(body))
	req.Header.Set("Authorization", "Bearer "+admin)
	req.Header.Set("X-Workspace-Id", "zafiro-devices")
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var ack fields
	if json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&ack) != nil || resp.StatusCode != 200 || (on && ack["success"] != true) || (!on && ack["status"] != "success") {
		return fmt.Errorf("gateway declined %s (%d)", method, resp.StatusCode)
	}
	return nil
}
func connect(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) || r.Header.Get("Origin") != "" {
		http.NotFound(w, r)
		return
	}
	hash, err := os.ReadFile("devices/" + id)
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	digest := sha256.Sum256([]byte(token))
	if err != nil || !ok || len(token) < 32 || subtle.ConstantTimeCompare(hash, digest[:]) != 1 {
		http.Error(w, "unauthorized", 401)
		return
	}
	d := &device{replies: make(chan status, 1), done: make(chan struct{})}
	up := websocket.Upgrader{HandshakeTimeout: 5 * time.Second}
	c, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer c.Close()
	d.ws = c
	if _, exists := devices.LoadOrStore(id, d); exists {
		return
	}
	defer devices.Delete(id)
	current, _ := os.ReadFile("devices/" + id)
	if !bytes.Equal(hash, current) {
		return
	}
	defer func() {
		if err := register(id, false); err != nil {
			log.Print(err)
		} else {
			log.Print(id, " removed")
		}
	}()
	defer close(d.done)
	if err = register(id, true); err != nil {
		log.Print(err)
		return
	}
	c.SetReadLimit(1024)
	reset := func() { d.seen.Store(time.Now().Unix()); c.SetReadDeadline(time.Now().Add(40 * time.Second)) }
	reset()
	c.SetPingHandler(func(s string) error {
		reset()
		return c.WriteControl(websocket.PongMessage, []byte(s), time.Now().Add(3*time.Second))
	})
	d.mu.Lock()
	c.SetWriteDeadline(time.Now().Add(3 * time.Second))
	err = c.WriteMessage(websocket.TextMessage, []byte("registered"))
	d.mu.Unlock()
	if err != nil {
		return
	}
	d.ready.Store(true)
	defer d.ready.Store(false)
	log.Print(id, " registered")
	for {
		var s status
		if c.ReadJSON(&s) != nil || s.Model == "" || len(s.Model) > 100 || s.SDK < 1 || s.Uptime < 0 {
			return
		}
		reset()
		select {
		case d.replies <- s:
		default:
			return
		}
	}
}

func (d *device) query() (status, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.ws.SetWriteDeadline(time.Now().Add(3 * time.Second))
	if err := d.ws.WriteMessage(websocket.TextMessage, []byte("device_status")); err != nil {
		return status{}, err
	}
	select {
	case s := <-d.replies:
		return s, nil
	case <-d.done:
		return status{}, fmt.Errorf("disconnected")
	case <-time.After(6 * time.Second):
		d.ws.Close()
		return status{}, fmt.Errorf("timeout")
	}
}

func mcp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	v, ok := devices.Load(id)
	if !ok {
		http.NotFound(w, r)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Name            string `json:"name"`
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"params"`
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 32768)).Decode(&req) != nil {
		http.Error(w, "invalid request", 400)
		return
	}
	if len(req.ID) == 0 {
		w.WriteHeader(202)
		return
	}
	response := fields{"jsonrpc": "2.0", "id": req.ID}
	result := fields{}
	name := "device_status_" + id
	switch req.Method {
	case "initialize":
		result = fields{"protocolVersion": req.Params.ProtocolVersion, "capabilities": fields{"tools": fields{}}, "serverInfo": fields{"name": "zafiro_" + id, "version": "1.0"}}
	case "ping":
	case "tools/list":
		result["tools"] = []fields{{"name": name, "description": "Read the paired Android model, API level and uptime", "inputSchema": fields{"type": "object", "properties": fields{}, "additionalProperties": false}}}
	case "tools/call":
		if req.Params.Name != name {
			response["error"] = fields{"code": -32602, "message": "Unknown tool"}
			break
		}
		s, err := v.(*device).query()
		if err != nil {
			response["error"] = fields{"code": -32000, "message": "Device offline"}
			break
		}
		data, _ := json.Marshal(s)
		result["content"] = []fields{{"type": "text", "text": string(data)}}
	default:
		response["error"] = fields{"code": -32601, "message": "Method not found"}
	}
	if response["error"] == nil {
		response["result"] = result
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(response)
}
func main() {
	b, err := os.ReadFile("admin")
	if err != nil {
		log.Fatal(err)
	}
	admin = strings.TrimSpace(string(b))
	if admin == "" {
		log.Fatal("missing gateway key")
	}
	local := http.NewServeMux()
	local.HandleFunc("POST /mcp/{id}", mcp)
	go func() {
		log.Fatal((&http.Server{Addr: "127.0.0.1:18792", Handler: local, ReadTimeout: 8 * time.Second, WriteTimeout: 15 * time.Second}).ListenAndServe())
	}()
	public := http.NewServeMux()
	public.HandleFunc("GET /devices/register/{id}", connect)
	credentials, err := os.ReadFile("login.bcrypt")
	user, hash, ok := strings.Cut(strings.TrimSpace(string(credentials)), ":")
	loginUser, loginHash = user, []byte(hash)
	_, hashErr := bcrypt.Cost(loginHash)
	if err != nil || !ok || user == "" || hashErr != nil {
		log.Fatal("invalid login configuration")
	}
	ip, err := os.ReadFile("ip")
	if err != nil {
		log.Fatal(err)
	}
	publicIP = strings.TrimSpace(string(ip))
	public.HandleFunc("/devices/{$}", dashboard)
	srv := http.Server{Addr: "127.0.0.1:18793", Handler: public, ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	log.Fatal(srv.ListenAndServe())
}
