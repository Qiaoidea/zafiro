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
type toolEvent struct {
	At     int64  `json:"at"`
	Tool   string `json:"tool"`
	Op     string `json:"op"`
	Result string `json:"result"`
}

func (e toolEvent) When() string { return time.Unix(e.At, 0).UTC().Format("01-02 15:04:05 UTC") }

type grant struct {
	History                                                 []toolEvent
	LastSuccess                                             int64
	ApprovedBy, ChangedBy                                   string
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
	if scopedTools(g.Tools) || g.Selection != "" {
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

func recordUse(g grant, tool, op, result string) bool {
	guard.Lock()
	defer guard.Unlock()
	current, ok := grants[g.ID]
	if !ok || current.Pair != g.Pair {
		return false
	}
	now := time.Now()
	current.Calls++
	current.LastTool = tool
	current.LastCall = now.Unix()
	if result == "ok" && current.Token == g.Token && current.Selection == g.Selection {
		current.LastSuccess = now.UnixMilli()
	}
	current.History = append([]toolEvent{{now.Unix(), tool, op, result}}, current.History...)
	if len(current.History) > 30 {
		current.History = current.History[:30]
	}
	return saveGrant(current) == nil
}

func canResume(g grant, d *device, now int64) bool {
	if d.window == 0 || g.State != "active" || g.Token == "" || g.Until*1000 <= now || g.Pair != d.pair || g.Selection == "" || g.Selection != d.selection || g.LastSuccess <= 0 || now < g.LastSuccess || now-g.LastSuccess > d.window*1000 {
		return false
	}
	for _, t := range g.Tools {
		if !slices.Contains(d.tools, t) {
			return false
		}
	}
	return true
}

func invalidatePrevious(id string, d *device) error {
	guard.Lock()
	defer guard.Unlock()
	for _, g := range grants {
		if g.Device == id && g.Pair == d.pair && (d.window > 0 || g.Selection != "" && g.Selection != d.selection) && (g.State == "pending" || g.State == "active" || g.State == "approved") {
			if canResume(g, d, time.Now().UnixMilli()) {
				continue
			}
			g.ChangedBy = "session"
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
	if issue := supportIssue(in.Device, in.Tools); issue != "" {
		http.Error(w, issue, http.StatusConflict)
		return
	}
	// A display name is not an identity. A retry must prove ownership and
	// must never silently fall through to creating a second application.
	if len(r.Header.Values("Authorization")) != 0 {
		key := bearer(r)
		slices.Sort(in.Tools)
		for _, g := range grants {
			if !match(g.Receipt, key) && !match(g.Token, key) {
				continue
			}
			phase := g.phase()
			if phase != "pending" && phase != "approved" && phase != "active" {
				jsonOut(w, 403, fields{"state": phase})
				return
			}
			tools := slices.Clone(g.Tools)
			slices.Sort(tools)
			if g.Agent != in.Agent || g.Device != in.Device || strings.TrimSpace(g.Purpose) != strings.TrimSpace(in.Purpose) ||
				!slices.Equal(tools, in.Tools) || g.Selection != scopeFor(in.Device, in.Tools) {
				http.Error(w, "application changed", 409)
				return
			}
			jsonOut(w, 200, fields{"id": g.ID, "state": phase, "expires": g.Until})
			return
		}
		http.Error(w, "invalid application credential", 401)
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
		if (g.Selection != "" || scopedTools(g.Tools)) && scopeFor(g.Device, g.Tools) != g.Selection {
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
	if (g.Selection != "" || scopedTools(g.Tools)) && scopeFor(g.Device, g.Tools) == "" {
		return "设备离线，请核对注册状态，重连后刷新并检查是否需要重新申请。"
	}
	if issue := supportIssue(g.Device, g.Tools); issue != "" {
		if issue == offlineIssue {
			return "设备离线，请先重新连接 JP。"
		}
		return "本次注册未提供所申请的工具，请检查手机共享设置。"
	}
	return ""
}

func decide(id, action string) error { return decideBy(id, action, "admin") }
func decideBy(id, action, actor string) error {
	g, ok := grants[id]
	if !ok {
		return errors.New("unknown request")
	}
	phase := g.phase()
	g.ChangedBy = actor
	switch {
	case action == "approve" && g.ApprovalBlock() == "":
		g.State = "approved"
		g.ApprovedBy = actor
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

const offlineIssue = "device offline"

func supportIssue(id string, tools []string) string {
	if d, ok := devices.Load(id); ok {
		if !d.(*device).ready.Load() {
			return "device registering"
		}
	} else {
		var known struct{ Window int64 }
		raw, _ := os.ReadFile(filepath.Join(stateDir, "caps-"+id))
		if json.Unmarshal(raw, &known) != nil || known.Window > 0 {
			return offlineIssue
		}
	}
	caps := available(id)
	for _, t := range tools {
		if !slices.Contains(caps, t) {
			return "device has not advertised these tools"
		}
	}
	if scopedTools(tools) && scopeFor(id, tools) == "" {
		if _, online := devices.Load(id); !online {
			return offlineIssue
		}
		return "device scope unavailable"
	}
	return ""
}
