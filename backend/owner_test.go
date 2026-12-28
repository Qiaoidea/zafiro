package main

import (
	"crypto/sha256"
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
	if grants["mine"].State != "approved" || decide("mine", "deny") == nil {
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
