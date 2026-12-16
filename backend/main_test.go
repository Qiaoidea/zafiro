package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// 保护：服务名中的下划线会让 JP 把同一前缀的设备路由到错误的服务。
func TestGatewayContract(t *testing.T) {
	old := client
	defer func() { client = old }()
	client = &http.Client{Transport: transportFunc(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("X-Workspace-Id") != "zafiro-devices" {
			t.Fatal("missing workspace isolation")
		}
		w := httptest.NewRecorder()
		switch r.Method {
		case "POST":
			var body struct {
				Servers map[string]map[string]string `json:"mcpServers"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			got := body.Servers["zafiro-phone-2"]
			if r.URL.Path != "/deploy" || got["gateway_protocol"] != "streamhttp" || got["url"] != "http://127.0.0.1:18792/mcp/phone_2" {
				t.Fatal("invalid device route")
			}
			w.WriteString(`{"success":false}`)
		case "DELETE":
			if r.URL.Path != "/delete" || r.URL.Query().Get("name") != "zafiro-phone-2" {
				t.Fatal("wrong removal target")
			}
			w.WriteString(`{"status":"success"}`)
		default:
			t.Fatal(r.Method)
		}
		return w.Result(), nil
	})}
	if register("phone_2", true) == nil {
		t.Fatal("accepted rejected deployment")
	}
	if err := register("phone_2", false); err != nil {
		t.Fatal(err)
	}
}

type transportFunc func(*http.Request) (*http.Response, error)

func (f transportFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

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
