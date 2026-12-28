// The provider socket accepts only locally advertised, typed operations.
package main

import (
	"bytes"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"github.com/gorilla/websocket"
	"golang.org/x/crypto/bcrypt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type fields = map[string]any
type status struct {
	Control    json.RawMessage `json:"control,omitempty"`
	Selected   json.RawMessage `json:"selected,omitempty"`
	Identified bool            `json:"identified,omitempty"`
	Model      string          `json:"model"`
	SDK        int             `json:"sdk"`
	Uptime     int64           `json:"uptimeMs"`
}

var catalog = map[string]string{
	memoryPrefix + "status":     "小布记忆 · 已选记录数",
	memoryPrefix + "list":       "小布记忆 · 标题、分类和 ID，不含正文",
	memoryPrefix + "categories": "小布记忆 · 按分类计数",
	memoryPrefix + "search":     "小布记忆 · 检索标题、分类和正文，返回匹配的元数据",
	memoryPrefix + "detail":     "小布记忆 · 按 ID 读取一条完整的已选文本",
	memoryPrefix + "export":     "小布记忆 · 按明确的 ID 导出 1 至 5 条完整文本",
	"device_status":             "查询设备型号、Android API 级别和开机毫秒数",
	"identify_device":           "在目标终端显示一次固定识别提示",
}

type device struct {
	window       int64
	ownerSession string
	selection    string
	pair         string
	tools        []string
	waiting      atomic.Bool
	ready        atomic.Bool
	seen         atomic.Int64
	ws           *websocket.Conn
	mu           sync.Mutex
	replies      chan status
	done         chan struct{}
}

var devices sync.Map
var validID = regexp.MustCompile("^[a-z0-9_]{1,24}$")

func connect(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !validID.MatchString(id) || r.Header.Get("Origin") != "" {
		http.NotFound(w, r)
		return
	}
	hash, err := os.ReadFile("devices/" + id)
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	providerHash := sha256.Sum256([]byte(token))
	if err != nil || !ok || len(token) < 32 || subtle.ConstantTimeCompare(hash, providerHash[:]) != 1 {
		http.Error(w, "unauthorized", 401)
		return
	}
	tools := strings.Split(r.Header.Get("X-Zafiro-Tools"), ",")
	if len(tools) == 1 && tools[0] == "" {
		tools = []string{"device_status"}
	}
	for i, t := range tools {
		if catalog[t] == "" || slices.Contains(tools[:i], t) {
			http.Error(w, "invalid capabilities", 400)
			return
		}
	}
	selection := r.Header.Get("X-Zafiro-Selection")
	var window int64
	if h := r.Header.Get("X-Zafiro-Window"); h != "" {
		window, err = strconv.ParseInt(h, 10, 64)
		if err != nil || window < 5 || window > 300 || !selectionID.MatchString(selection) || r.Header.Get("X-Zafiro-Owner") == "" {
			http.Error(w, "invalid window", 400)
			return
		}
	}
	if window == 0 && (scopedTools(tools) && !selectionID.MatchString(selection) || !scopedTools(tools) && selection != "") {
		http.Error(w, "invalid selection", 400)
		return
	}
	owner := r.Header.Get("X-Zafiro-Owner")
	if owner != "" && !selectionID.MatchString(owner) {
		http.Error(w, "invalid owner session", 400)
		return
	}
	d := &device{window: window, ownerSession: owner, selection: selection, tools: tools, pair: digest(token), replies: make(chan status, 1), done: make(chan struct{})}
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
	if invalidatePrevious(id, d) != nil {
		return
	}
	caps, _ := json.Marshal(fields{"Pair": d.pair, "Tools": d.tools, "Window": d.window})
	if err := os.WriteFile(filepath.Join(stateDir, "caps-"+id), caps, 0600); err != nil {
		return
	}
	defer log.Print(id, " removed")
	defer close(d.done)
	c.SetReadLimit(5 * 1024 * 1024)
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
		if readErr := c.ReadJSON(&s); readErr != nil {
			if d.window > 0 && websocket.IsCloseError(readErr, 4001) {
				d.ready.Store(false)
				if err := invalidatePrevious(id, &device{pair: d.pair, window: d.window}); err != nil {
					log.Printf("disconnect cleanup failed for %s", id)
				}
			}
			return
		}
		if !d.waiting.Swap(false) {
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

func (d *device) query(tool string, args fields, g grant) (status, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	guard.Lock()
	current := grants[g.ID]
	if !d.ready.Load() || current.phase() != "active" || current.Pair != d.pair || ((d.window > 0 || scopedTools(current.Tools)) && current.Selection != d.selection) || !slices.Contains(current.Tools, tool) || !slices.Contains(d.tools, tool) {
		guard.Unlock()
		return status{}, fmt.Errorf("not authorized")
	}
	d.waiting.Store(true)
	d.ws.SetWriteDeadline(time.Now().Add(3 * time.Second))
	body := payload(tool, args)
	if controls[tool] != "" {
		body, _ = json.Marshal(fields{"tool": tool, "arguments": args, "grant": g.ID})
	}
	err := d.ws.WriteMessage(websocket.TextMessage, body)
	guard.Unlock()
	if err != nil {
		d.ws.Close()
		return status{}, err
	}
	select {
	case s := <-d.replies:
		if controls[tool] != "" && len(s.Control) > 0 && s.Control[0] == '{' {
			return s, nil
		}
		if strings.HasPrefix(tool, memoryPrefix) && len(s.Selected) > 0 && (s.Selected[0] == '{' || string(s.Selected) == "null") {
			return s, nil
		}
		if tool == "identify_device" && s.Identified {
			return status{Identified: true}, nil
		}
		if tool == "device_status" && len(s.Selected) == 0 && s.Model != "" && len(s.Model) <= 100 && s.SDK > 0 && s.Uptime >= 0 && !s.Identified {
			return s, nil
		}
		return status{}, fmt.Errorf("invalid response")
	case <-d.done:
		return status{}, fmt.Errorf("disconnected")
	case <-time.After(15 * time.Second):
		d.ws.Close()
		return status{}, fmt.Errorf("timeout")
	}
}

func mcp(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	g, allowed := authorized(bearer(r), id)
	if !allowed {
		w.Header().Set("WWW-Authenticate", "Bearer")
		http.Error(w, "unauthorized", 401)
		return
	}
	v, ok := devices.Load(id)
	if !ok || !v.(*device).ready.Load() || v.(*device).pair != g.Pair {
		http.Error(w, "device offline", 503)
		return
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Arguments       map[string]any `json:"arguments"`
			Name            string         `json:"name"`
			ProtocolVersion string         `json:"protocolVersion"`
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
	d := v.(*device)
	tools := []fields{}
	for _, t := range d.tools {
		if slices.Contains(g.Tools, t) {
			tools = append(tools, fields{"name": t, "description": catalog[t], "inputSchema": inputSchema(t)})
		}
	}
	switch req.Method {
	case "initialize":
		result = fields{"protocolVersion": req.Params.ProtocolVersion, "capabilities": fields{"tools": fields{}}, "serverInfo": fields{"name": "zafiro_" + id, "version": "1.0"}}
	case "ping":
	case "tools/list":
		result["tools"] = tools
	case "tools/call":
		name := req.Params.Name
		if !validInput(name, req.Params.Arguments) || !slices.Contains(d.tools, name) || !slices.Contains(g.Tools, name) {
			if catalog[name] != "" {
				recordUse(g, name, "", "denied")
			}
			response["error"] = fields{"code": -32602, "message": "Tool or arguments not allowed"}
			break
		}
		s, err := d.query(name, req.Params.Arguments, g)
		op := ""
		if name == "screens" || name == "screen_operation" {
			op, _ = req.Params.Arguments["operation"].(string)
		}
		outcome := "ok"
		if err != nil {
			outcome = "failed"
		} else if controls[name] != "" {
			var reply struct {
				IsError bool     `json:"isError"`
				Content []fields `json:"content"`
			}
			if json.Unmarshal(s.Control, &reply) != nil || reply.IsError || len(reply.Content) == 0 {
				outcome = "failed"
			}
		} else if string(s.Selected) == "null" {
			outcome = "failed"
		}
		if !recordUse(g, name, op, outcome) {
			http.Error(w, "audit unavailable", 503)
			return
		}
		if _, valid := authorized(bearer(r), id); !valid {
			http.Error(w, "revoked", 403)
			return
		}
		if err != nil {
			response["error"] = fields{"code": -32000, "message": "Device offline"}
			break
		}
		if controls[name] != "" {
			var out struct {
				Content []fields `json:"content"`
				IsError bool     `json:"isError"`
			}
			if json.Unmarshal(s.Control, &out) != nil || len(out.Content) == 0 {
				response["error"] = fields{"code": -32001, "message": "Invalid tool response"}
				break
			}
			result["content"] = out.Content
			result["isError"] = out.IsError
			break
		}
		data, _ := json.Marshal(s)
		if strings.HasPrefix(name, memoryPrefix) {
			data = s.Selected
			if string(data) == "null" {
				result["isError"] = true
				data = []byte("Selection unavailable or invalid arguments")
			}
		}
		if name == "identify_device" {
			data = []byte(`{"identified":true}`)
		}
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
	if err := loadGrants(); err != nil {
		log.Fatal(err)
	}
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
	public := routes()
	srv := http.Server{Addr: "127.0.0.1:18793", Handler: public, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 18 * time.Second, IdleTimeout: 15 * time.Second, MaxHeaderBytes: 8192}
	log.Fatal(srv.ListenAndServe())
}

func routes() *http.ServeMux {
	public := http.NewServeMux()
	public.HandleFunc("GET /devices/register/{id}", connect)
	public.HandleFunc("GET /devices/register/{id}/requests", ownerRequests)
	public.HandleFunc("POST /devices/register/{id}/requests", ownerRequests)
	public.HandleFunc("/devices/{$}", dashboard)
	public.HandleFunc("POST /access", api(applyAccess))
	public.HandleFunc("POST /access/{request}/claim", api(claimAccess))
	public.HandleFunc("POST /mcp/{id}", api(mcp))
	return public
}
