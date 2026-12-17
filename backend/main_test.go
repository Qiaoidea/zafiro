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
	ws, _, err := websocket.DefaultDialer.Dial("ws"+srv.URL[4:]+"/devices/register/test", http.Header{"Authorization": {"Bearer " + secret}, "X-Zafiro-Tools": {"device_status,identify_device"}})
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
		r.Header.Set("Authorization", "Bearer "+key)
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
