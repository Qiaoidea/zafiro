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

// 保护：无登录会话或伪造来源的浏览器不能生成配对密钥。
func TestManagementRequiresLoginAndSameOrigin(t *testing.T) {
	for _, origin := range []string{"https://device.qiaoidea.site", "https://invalid.example"} {
		req := httptest.NewRequest("POST", "/devices/", strings.NewReader("action=add&id=probe"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Origin", origin)
		w := httptest.NewRecorder()
		dashboard(w, req)
		if w.Code != 403 {
			t.Fatal("unauthorized management request")
		}
	}
}

// 保护：隔夜打开的审批页不能误执行操作或让管理员停在无提示的 403 页面。
func TestExpiredApprovalShowsLogin(t *testing.T) {
	sessions["expired"] = time.Now().Add(-time.Minute)
	defer delete(sessions, "expired")
	req := httptest.NewRequest("POST", "/devices/", strings.NewReader("action=approve&request=old"))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "https://device.qiaoidea.site")
	req.AddCookie(&http.Cookie{Name: "__Host-zafiro", Value: "expired"})
	w := httptest.NewRecorder()
	dashboard(w, req)
	if w.Code != 403 || !strings.Contains(w.Body.String(), "本次操作未执行") || !strings.Contains(w.Body.String(), "管理员登录") {
		t.Fatal("missing session recovery")
	}
}

// 保护：回执不能调用设备，授权不得跨设备、工具或配对周期复用。
func TestApproval(t *testing.T) {
	grants = map[string]grant{}
	t.Chdir(t.TempDir())
	for _, dir := range []string{"devices", stateDir} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	secret := randomKey()
	pair := func(key string) {
		sum := sha256.Sum256([]byte(key))
		if err := os.WriteFile("devices/test", sum[:], 0600); err != nil {
			t.Fatal(err)
		}
	}
	pair(secret)
	mux := routes()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+srv.URL[4:]+"/devices/register/test", http.Header{"Authorization": {"Bearer " + secret}, "X-Zafiro-Tools": {"device_status,identify_device,breeno_memory_search,breeno_memory_detail,screens,screenshot"}, "X-Zafiro-Selection": {"00000000-0000-4000-8000-000000000001"}})
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	if _, b, e := ws.ReadMessage(); e != nil || string(b) != "registered" {
		t.Fatal(e)
	}
	go func() {
		for {
			_, b, e := ws.ReadMessage()
			if e != nil {
				return
			}
			if string(b) == `{"arguments":{"query":"sample"},"tool":"breeno_memory_search"}` {
				ws.WriteJSON(fields{"selected": fields{"items": []string{"sample-id"}}})
				continue
			}
			var call struct {
				Grant, Tool string
				Arguments   fields
			}
			if json.Unmarshal(b, &call) == nil && call.Tool == "screens" && call.Arguments["operation"] == "list" && len(call.Grant) == 16 {
				ws.WriteJSON(fields{"control": fields{"content": []fields{{"type": "text", "text": "phone"}}}})
				continue
			}
			if string(b) != "identify_device" {
				ws.Close()
				return
			}
			ws.WriteJSON(status{Identified: true})
		}
	}()
	sessions["test"] = time.Now().Add(time.Hour)
	defer delete(sessions, "test")
	post := func(path, body, key string, want int) string {
		t.Helper()
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		if key != "" {
			r.Header.Set("Authorization", "Bearer "+key)
		}
		if path == "/devices/" {
			r.Header.Set("Origin", "https://device.qiaoidea.site")
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			r.AddCookie(&http.Cookie{Name: "__Host-zafiro", Value: "test"})
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s got %d want %d", path, w.Code, want)
		}
		return w.Body.String()
	}
	field := func(body, k string) string {
		var v fields
		if json.Unmarshal([]byte(body), &v) != nil || v[k] == nil {
			t.Fatal(k)
		}
		return v[k].(string)
	}
	// Reapplying only reads the original grant, even across claim and reload.
	retryBody := `{"agent":"same","device":"test","purpose":"repeat","tools":["device_status","identify_device"]}`
	originalRequest := post("/access", retryBody, "", 201)
	rid, proof := field(originalRequest, "id"), field(originalRequest, "receipt")
	checkRetry := func(key, state string) {
		t.Helper()
		before := grants[rid]
		result := post("/access", strings.Replace(retryBody, `"device_status","identify_device"`, `"identify_device","device_status"`, 1), key, 200)
		if field(result, "id") != rid || field(result, "state") != state || strings.Contains(result, key) || grants[rid].Until != before.Until || len(grants) != 1 {
			t.Fatal("retry changed grant")
		}
	}
	checkRetry(proof, "pending")
	post("/access", retryBody, randomKey(), 401)
	for _, changed := range []string{strings.Replace(retryBody, "same", "other", 1), strings.Replace(retryBody, "repeat", "other", 1), strings.Replace(retryBody, `"device_status",`, "", 1)} {
		post("/access", changed, proof, 409)
	}
	post("/devices/", "action=approve&request="+rid, "", 303)
	checkRetry(proof, "approved")
	activeKey := field(post("/access/"+rid+"/claim", "", proof, 200), "token")
	post("/access", retryBody, proof, 401)
	if err := loadGrants(); err != nil {
		t.Fatal(err)
	}
	checkRetry(activeKey, "active")
	post("/devices/", "action=withdraw&request="+rid, "", 303)
	post("/access", retryBody, activeKey, 401)
	// A search-only grant cannot fetch bodies, accept extra keys or follow a new selection.
	app := post("/access", `{"agent":"tester","device":"test","purpose":"sample","tools":["breeno_memory_search"]}`, "", 201)
	id := field(app, "id")
	// 保护：手机断线时保留申请并给出可操作提示，同一选区重连后可审批。
	original, _ := devices.LoadAndDelete("test")
	body := post("/devices/", "action=approve&request="+id, "", 409)
	if !strings.Contains(body, "设备离线") || strings.Contains(body, `value="approve"`) || !strings.Contains(body, "?refresh=") || grants[id].State != "pending" {
		t.Fatal("invalid offline approval state")
	}
	devices.Store("test", original)
	post("/devices/", "action=approve&request="+id, "", 303)
	token := field(post("/access/"+id+"/claim", "", field(app, "receipt"), 200), "token")
	search := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"breeno_memory_search","arguments":{"query":"sample"}}}`
	if !strings.Contains(post("/mcp/test", search, token, 200), "sample-id") {
		t.Fatal("missing search response")
	}
	for _, operation := range []string{strings.Replace(search, `"query"`, `"extra":1,"query"`, 1), strings.Replace(strings.Replace(search, "_search", "_detail", 1), `"query":"sample"`, `"id":"00000000-0000-4000-8000-000000000001"`, 1)} {
		if !strings.Contains(post("/mcp/test", operation, token, 200), "-32602") {
			t.Fatal("unexpected tool relay")
		}
	}
	if grants[id].Calls != 3 || grants[id].History[0].Result != "denied" || grants[id].History[1].Result != "denied" || grants[id].History[2].Tool != "breeno_memory_search" || grants[id].History[2].Result != "ok" {
		t.Fatal("missing audit")
	}
	// A list grant must never authorize capture, another operation outside the schema or a new session.
	req := post("/access", `{"agent":"reader","device":"test","purpose":"screen test","tools":["screens"]}`, "", 201)
	gid := field(req, "id")
	post("/devices/", "action=approve&request="+gid, "", 303)
	key := field(post("/access/"+gid+"/claim", "", field(req, "receipt"), 200), "token")
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"screens","arguments":{"operation":"list"}}}`
	if !strings.Contains(post("/mcp/test", list, key, 200), "phone") || grants[gid].Calls != 1 {
		t.Fatal("missing screen result or audit")
	}
	for _, bad := range []string{strings.Replace(list, `"list"`, `"open","kind":"browser"`, 1), strings.Replace(list, `"screens","arguments":{"operation":"list"`, `"screenshot","arguments":{"screen":"phone"`, 1)} {
		if !strings.Contains(post("/mcp/test", bad, key, 200), "-32602") {
			t.Fatal("unexpected screen relay")
		}
	}
	v, _ := devices.Load("test")
	old := v.(*device)
	changed := &device{pair: old.pair, tools: old.tools, selection: "00000000-0000-4000-8000-000000000002"}
	changed.ready.Store(true)
	devices.Store("test", changed)
	post("/mcp/test", list, key, 401)
	post("/mcp/test", search, token, 401)
	if err := invalidatePrevious("test", changed); err != nil {
		t.Fatal(err)
	}
	devices.Store("test", old)
	post("/mcp/test", search, token, 401)
	for _, action := range []string{"deny", "expire", "withdraw", "rebind"} {
		app := post("/access", `{"agent":"tester","device":"test","purpose":"test","tools":["identify_device"]}`, "", 201)
		id, receipt := field(app, "id"), field(app, "receipt")
		claim := "/access/" + id + "/claim"
		post(claim, "", receipt, 202)
		req := httptest.NewRequest("GET", "/devices/", nil)
		req.AddCookie(&http.Cookie{Name: "__Host-zafiro", Value: "test"})
		page := httptest.NewRecorder()
		mux.ServeHTTP(page, req)
		if !strings.Contains(page.Body.String(), id) || strings.Contains(page.Body.String(), receipt) || !strings.Contains(page.Body.String(), "添加设备") {
			t.Fatal("invalid admin page")
		}
		post("/mcp/test", "", receipt, 401)
		if action == "deny" {
			post("/devices/", "action=deny&request="+id, "", 303)
			post(claim, "", receipt, 403)
			continue
		}
		post("/devices/", "action=approve&request="+id, "", 303)
		key := field(post(claim, "", receipt, 200), "token")
		post(claim, "", receipt, 401)
		grants = map[string]grant{}
		if err := loadGrants(); err != nil {
			t.Fatal(err)
		}
		if action == "expire" {
			g := grants[id]
			g.Until = time.Now().Unix() - 1
			grants[id] = g
			post("/mcp/test", "", key, 401)
			continue
		}
		post("/mcp/other", "", key, 401)
		list := post("/mcp/test", `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`, key, 200)
		if strings.Contains(list, "device_status") || !strings.Contains(list, "identify_device") {
			t.Fatal(list)
		}
		call := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"identify_device"}}`
		if !strings.Contains(post("/mcp/test", strings.ReplaceAll(call, "identify_device", "device_status"), key, 200), "-32602") {
			t.Fatal("scope")
		}
		if !strings.Contains(post("/mcp/test", call, key, 200), "identified") {
			t.Fatal("relay")
		}
		if action == "withdraw" {
			post("/devices/", "action=withdraw&request="+id, "", 303)
		} else {
			post("/devices/", "action=revoke&id=test", "", 303)
			pair(randomKey())
		}
		post("/mcp/test", call, key, 401)
	}
}
