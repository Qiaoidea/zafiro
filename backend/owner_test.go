package main

import (
	"crypto/sha256"
	"encoding/json"
	"github.com/gorilla/websocket"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestOwnerDecisions(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"devices", stateDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	old := grants
	grants = map[string]grant{}
	defer func() { grants = old }()
	key := randomKey()
	hash := sha256.Sum256([]byte(key))
	if err := os.WriteFile("devices/phone", hash[:], 0600); err != nil {
		t.Fatal(err)
	}
	d := &device{pair: digest(key), ownerSession: "00000000-0000-4000-8000-000000000001", tools: []string{"device_status"}}
	d.ready.Store(true)
	devices.Store("phone", d)
	defer devices.Delete("phone")
	g := grant{ID: "mine", Device: "phone", Pair: d.pair, State: "pending", Receipt: "private", Tools: d.tools, Until: time.Now().Unix() + 3600}
	grants[g.ID] = g
	other := g
	other.ID = "foreign"
	other.Device = "other"
	grants[other.ID] = other
	mux := routes()
	request := func(method, session, secret, body string, code int) string {
		t.Helper()
		r := httptest.NewRequest(method, "/devices/register/phone/requests", strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+secret)
		r.Header.Set("X-Zafiro-Owner", session)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("want %d got %d", code, w.Code)
		}
		return w.Body.String()
	}
	request("GET", "stale", key, "", 403)
	request("GET", d.ownerSession, randomKey(), "", 403)
	body := request("GET", d.ownerSession, key, "", 200)
	if strings.Contains(body, "foreign") || strings.Contains(body, "private") || !strings.Contains(body, "mine") {
		t.Fatal("bad owner list")
	}
	request("POST", d.ownerSession, key, `{"id":"foreign","action":"approve"}`, 404)
	request("POST", d.ownerSession, key, `{"id":"mine","action":"approve"}`, 200)
	if grants["mine"].ApprovedBy != "phone" || grants["mine"].State != "approved" || decide("mine", "deny") == nil {
		t.Fatal("decision overwritten")
	}
	request("POST", d.ownerSession, key, `{"id":"mine","action":"approve"}`, 409)
	request("POST", d.ownerSession, key, `{"id":"mine","action":"withdraw"}`, 200)
	if grants["mine"].State != "revoked" {
		t.Fatal("not revoked")
	}
	d.ready.Store(false)
	request("GET", d.ownerSession, key, "", 403)
}

// A recent denial or a different phone session must not preserve an old bearer.
func TestResumeRequiresRecentSuccessAndUnchangedConsent(t *testing.T) {
	now := time.Now().UnixMilli()
	g := grant{State: "active", Token: "test", Selection: "s", Pair: "p", Tools: []string{"screens"}, Until: now/1000 + 60, LastSuccess: now - 30000}
	d := &device{window: 30, pair: "p", selection: "s", tools: g.Tools}
	if !canResume(g, d, now) {
		t.Fatal("boundary should resume")
	}
	for _, change := range []func(*grant){
		func(g *grant) { g.LastSuccess--; g.LastCall = now / 1000 },
		func(g *grant) { g.Selection = "manual-stop" },
		func(g *grant) { g.State = "revoked" },
		func(g *grant) { g.Pair = "other" },
		func(g *grant) { g.Tools = []string{"open"} },
		func(g *grant) { g.Until = now / 1000 },
	} {
		copy := g
		change(&copy)
		if canResume(copy, d, now) {
			t.Fatal("unsafe resume")
		}
	}
}

func TestAuditIsBoundedAndFailuresDoNotExtendWindow(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir(stateDir, 0700); err != nil {
		t.Fatal(err)
	}
	old := grants
	defer func() { grants = old }()
	g := grant{ID: "audit", Token: "k", State: "active", Until: time.Now().Unix() + 600}
	grants = map[string]grant{g.ID: g}
	if !recordUse(g, "screens", "list", "ok") {
		t.Fatal("audit failed")
	}
	success := grants[g.ID].LastSuccess
	for i := 0; i < 32; i++ {
		if !recordUse(g, "open", "", "failed") {
			t.Fatal("audit failed")
		}
	}
	if len(grants[g.ID].History) != 30 || success == 0 || grants[g.ID].LastSuccess != success {
		t.Fatal("invalid audit history")
	}
}

// Runs the real registration, owner API and grant store across a broken socket and a stop.
func TestDeviceGrantContinuity(t *testing.T) {
	t.Chdir(t.TempDir())
	for _, dir := range []string{"devices", stateDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	old := grants
	grants = map[string]grant{}
	defer func() { grants = old }()
	key := randomKey()
	hash := sha256.Sum256([]byte(key))
	if err := os.WriteFile("devices/resume", hash[:], 0600); err != nil {
		t.Fatal(err)
	}
	mux := routes()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	session := "00000000-0000-4000-8000-000000000001"
	h := http.Header{"Authorization": {"Bearer " + key}, "X-Zafiro-Owner": {session}, "X-Zafiro-Tools": {"device_status"}, "X-Zafiro-Window": {"30"}, "X-Zafiro-Selection": {session}}
	connect := func() *websocket.Conn {
		c, _, err := websocket.DefaultDialer.Dial("ws"+srv.URL[4:]+"/devices/register/resume", h)
		if err != nil {
			t.Fatal(err)
		}
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		if _, msg, err := c.ReadMessage(); err != nil || string(msg) != "registered" {
			t.Fatal("register", err)
		}
		for i := 0; i < 100; i++ {
			if v, ok := devices.Load("resume"); ok && v.(*device).ready.Load() {
				return c
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("not ready")
		return nil
	}
	closeSocket := func(c *websocket.Conn, manual bool) {
		if manual {
			c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(4001, "stop"), time.Now().Add(time.Second))
		}
		c.Close()
		for i := 0; i < 200; i++ {
			if _, ok := devices.Load("resume"); !ok {
				return
			}
			time.Sleep(time.Millisecond * 5)
		}
		t.Fatal("device still registered")
	}
	api := func(method, path, body string, code int) string {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header = h.Clone()
		if path == "/access" {
			r.Header = make(http.Header)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: got %d", path, w.Code)
		}
		return w.Body.String()
	}
	c := connect()
	path := "/devices/register/resume/requests"
	req := api("POST", "/access", `{"agent":"fixture","purpose":"local","device":"resume","tools":["device_status"]}`, 201)
	var a struct{ ID, Receipt string }
	json.Unmarshal([]byte(req), &a)
	if err := decide(a.ID, "approve"); err != nil {
		t.Fatal(err)
	}
	h.Set("Authorization", "Bearer "+a.Receipt)
	claim := api("POST", "/access/"+a.ID+"/claim", "{}", 200)
	var auth struct{ Token string }
	json.Unmarshal([]byte(claim), &auth)
	h.Set("Authorization", "Bearer "+auth.Token)
	go func() {
		if _, _, err := c.ReadMessage(); err == nil {
			c.WriteJSON(status{Model: "fixture", SDK: 35})
		}
	}()
	api("POST", "/mcp/resume", `{"id":1,"method":"tools/call","params":{"name":"device_status"}}`, 200)
	h.Set("Authorization", "Bearer "+key)
	check := func(tool string, code int) {
		api("POST", path, `{"id":"`+a.ID+`","action":"check","tool":"`+tool+`"}`, code)
	}
	check("device_status", 200)
	check("screenshot", 403)
	body := api("GET", path, "", 200)
	if !strings.Contains(body, `"approvedBy":"admin"`) || !strings.Contains(body, `"result":"ok"`) {
		t.Fatal("missing device audit")
	}
	closeSocket(c, false)
	if got := api("POST", "/access", `{"agent":"fixture","purpose":"local","device":"resume","tools":["device_status"]}`, 409); strings.TrimSpace(got) != offlineIssue {
		t.Fatal(got)
	}
	next := connect()
	if got := api("POST", "/access", `{"agent":"fixture","purpose":"local","device":"resume","tools":["screenshot"]}`, 409); strings.TrimSpace(got) != "device has not advertised these tools" {
		t.Fatal(got)
	}
	if _, ok := authorized(auth.Token, "resume"); !ok {
		t.Fatal("recent grant lost")
	}
	check("device_status", 200)
	closeSocket(next, true)
	if _, ok := authorized(auth.Token, "resume"); ok {
		t.Fatal("manual stop did not revoke")
	}
}

func TestRegistrationTransitions(t *testing.T) {
	t.Chdir(t.TempDir())
	if supportIssue("newphone", []string{"device_status"}) != offlineIssue {
		t.Fatal("missing capabilities for offline device")
	}
	devices.Store("newphone", &device{})
	defer devices.Delete("newphone")
	if supportIssue("newphone", []string{"device_status"}) != "device registering" {
		t.Fatal("registration in progress")
	}
}
