package main

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// All changes are serialized by guard. Only hashes of receipts and tokens reach disk.
type grant struct {
	LastCall                                                int64
	LastTool                                                string
	Calls                                                   uint64
	Selection                                               string
	ID, Agent, Device, Purpose, Pair, State, Receipt, Token string
	Tools                                                   []string
	Created, Until                                          int64
}

var grants = map[string]grant{}
var validAgent = regexp.MustCompile("^[a-zA-Z0-9_.-]{1,48}$")
var stateDir = "access"

func digest(s string) string { sum := sha256.Sum256([]byte(s)); return hex.EncodeToString(sum[:]) }
func match(hash, secret string) bool {
	return len(secret) == 43 && subtle.ConstantTimeCompare([]byte(hash), []byte(digest(secret))) == 1
}
func pairHash(id string) string {
	if !validID.MatchString(id) {
		return ""
	}
	b, err := os.ReadFile(filepath.Join("devices", id))
	if err != nil || len(b) != 32 {
		return ""
	}
	return hex.EncodeToString(b)
}
func (g grant) phase() string {
	switch g.State {
	case "denied", "revoked":
		return g.State
	}
	if g.Until <= time.Now().Unix() {
		return "expired"
	}
	if g.Pair == "" || g.Pair != pairHash(g.Device) {
		return "revoked"
	}
	if memoryTools(g.Tools) {
		if g.Selection == "" {
			return "revoked"
		}
		if d, ok := devices.Load(g.Device); ok && d.(*device).ready.Load() && d.(*device).selection != g.Selection {
			return "revoked"
		}
	}
	return g.State
}
func (g grant) LastUse() string { return time.Unix(g.LastCall, 0).UTC().Format("01-02 15:04 UTC") }

func recordUse(g grant, tool string) bool {
	guard.Lock()
	defer guard.Unlock()
	current := grants[g.ID]
	if current.phase() != "active" || current.Token != g.Token {
		return false
	}
	current.Calls++
	current.LastTool = tool
	current.LastCall = time.Now().Unix()
	return saveGrant(current) == nil
}

func invalidatePrevious(id string, d *device) error {
	guard.Lock()
	defer guard.Unlock()
	for _, g := range grants {
		if g.Device == id && g.Pair == d.pair && g.Selection != "" && g.Selection != d.selection && (g.State == "pending" || g.State == "active" || g.State == "approved") {
			g.State = "revoked"
			g.Token = ""
			if err := saveGrant(g); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g grant) Deadline() string { return time.Unix(g.Until, 0).UTC().Format("01-02 15:04 UTC") }
func (g grant) Phase() string    { return g.phase() }
func loadGrants() error {
	b, err := os.ReadFile(filepath.Join(stateDir, "grants.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return json.Unmarshal(b, &grants)
}
func saveGrant(g grant) error {
	next := make(map[string]grant, len(grants)+1)
	for k, v := range grants {
		if v.Until > time.Now().Add(-7*24*time.Hour).Unix() {
			next[k] = v
		}
	}
	next[g.ID] = g
	f, err := os.CreateTemp(stateDir, ".new-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(next)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), filepath.Join(stateDir, "grants.json")); err != nil {
		return err
	}
	grants = next
	log.Printf("access id=%s agent=%s device=%s state=%s", g.ID, g.Agent, g.Device, g.State)
	return nil
}
func jsonOut(w http.ResponseWriter, code int, v fields) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}
func api(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if origin := r.Header.Get("Origin"); origin != "" && origin != "https://device.qiaoidea.site" {
			http.Error(w, "origin", 403)
			return
		}
		next(w, r)
	}
}
func applyAccess(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Agent, Device, Purpose string
		Tools                  []string
	}
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 2048)).Decode(&in) != nil || !validAgent.MatchString(in.Agent) || !validID.MatchString(in.Device) || len(strings.TrimSpace(in.Purpose)) < 1 || len([]rune(in.Purpose)) > 140 || len(in.Tools) < 1 || len(in.Tools) > len(catalog) {
		http.Error(w, "invalid application", 400)
		return
	}
	for i, t := range in.Tools {
		if catalog[t] == "" || slices.Contains(in.Tools[:i], t) {
			http.Error(w, "invalid tool", 400)
			return
		}
	}
	guard.Lock()
	defer guard.Unlock()
	pair := pairHash(in.Device)
	if pair == "" {
		http.Error(w, "unknown device", 404)
		return
	}
	if !supported(in.Device, in.Tools) {
		http.Error(w, "device has not advertised these tools", 409)
		return
	}
	pending := 0
	for _, v := range grants {
		if v.Device == in.Device && v.phase() == "pending" {
			pending++
		}
	}
	if pending >= 30 {
		http.Error(w, "application quota", 429)
		return
	}
	now := time.Now().Unix()
	receipt := randomKey()
	g := grant{Selection: scopeFor(in.Device, in.Tools), ID: randomKey()[:16], Agent: in.Agent, Device: in.Device, Purpose: in.Purpose, Pair: pair, Tools: in.Tools, State: "pending", Created: now, Until: now + 86400, Receipt: digest(receipt)}
	if err := saveGrant(g); err != nil {
		http.Error(w, "storage", 500)
		return
	}
	jsonOut(w, 201, fields{"id": g.ID, "receipt": receipt, "state": g.State, "expires": g.Until})
}
func bearer(r *http.Request) string {
	v, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return ""
	}
	return v
}
func claimAccess(w http.ResponseWriter, r *http.Request) {
	guard.Lock()
	defer guard.Unlock()
	g := grants[r.PathValue("request")]
	if !match(g.Receipt, bearer(r)) {
		http.Error(w, "invalid receipt", 401)
		return
	}
	switch phase := g.phase(); phase {
	case "pending":
		jsonOut(w, 202, fields{"state": phase})
	case "approved":
		if memoryTools(g.Tools) && scopeFor(g.Device, g.Tools) != g.Selection {
			http.Error(w, "selection offline", 409)
			return
		}
		token := randomKey()
		g.Token = digest(token)
		g.Receipt = ""
		g.State = "active"
		if saveGrant(g) != nil {
			http.Error(w, "storage", 500)
			return
		}
		jsonOut(w, 200, fields{"token": token, "expires": g.Until, "tools": g.Tools, "url": "https://device.qiaoidea.site/mcp/" + g.Device})
	default:
		jsonOut(w, 403, fields{"state": phase})
	}
}
func (g grant) ApprovalBlock() string {
	if g.phase() != "pending" {
		return "申请已处理、失效或选区已更换，请核对最新状态。"
	}
	if memoryTools(g.Tools) && scopeFor(g.Device, g.Tools) == "" {
		return "设备离线，无法确认小布选区。请在手机上重新打开「注册到 JP」，保留原选区，待设备上线后刷新申请。"
	}
	if !supported(g.Device, g.Tools) {
		return "本次注册未提供所申请的工具，请检查手机共享设置。"
	}
	return ""
}

func decide(id, action string) error {
	g, ok := grants[id]
	if !ok {
		return errors.New("unknown request")
	}
	phase := g.phase()
	switch {
	case action == "approve" && g.ApprovalBlock() == "":
		g.State = "approved"
		g.Until = time.Now().Add(24 * time.Hour).Unix()
	case action == "deny" && phase == "pending":
		g.State = "denied"
	case action == "withdraw" && (phase == "approved" || phase == "active"):
		g.State = "revoked"
		g.Token = ""
	default:
		return errors.New("invalid transition")
	}
	return saveGrant(g)
}
func authorized(key, id string) (grant, bool) {
	guard.Lock()
	defer guard.Unlock()
	if len(key) != 43 {
		return grant{}, false
	}
	hash := digest(key)
	for _, g := range grants {
		if g.Device == id && subtle.ConstantTimeCompare([]byte(hash), []byte(g.Token)) == 1 && g.phase() == "active" {
			return g, true
		}
	}
	return grant{}, false
}

func available(id string) []string {
	if d, ok := devices.Load(id); ok && d.(*device).ready.Load() && d.(*device).pair == pairHash(id) {
		return d.(*device).tools
	}
	var caps struct {
		Pair  string
		Tools []string
	}
	data, err := os.ReadFile(filepath.Join(stateDir, "caps-"+id))
	if err == nil && json.Unmarshal(data, &caps) == nil && caps.Pair == pairHash(id) {
		return caps.Tools
	}
	return nil
}
func supported(id string, tools []string) bool {
	if memoryTools(tools) && scopeFor(id, tools) == "" {
		return false
	}
	caps := available(id)
	for _, t := range tools {
		if !slices.Contains(caps, t) {
			return false
		}
	}
	return true
}
