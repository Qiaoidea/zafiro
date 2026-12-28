package main

import (
	"crypto/subtle"
	"encoding/json"
	"log"
	"net/http"
	"sort"
)

// Use the paired provider's current connection, never an agent bearer or dashboard cookie.
func ownerRequests(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := r.PathValue("id")
	guard.Lock()
	defer guard.Unlock()
	v, ok := devices.Load(id)
	if !ok || r.Header.Get("Origin") != "" {
		http.Error(w, "unavailable", 403)
		return
	}
	d := v.(*device)
	if !d.ready.Load() || d.ownerSession == "" || subtle.ConstantTimeCompare([]byte(d.ownerSession), []byte(r.Header.Get("X-Zafiro-Owner"))) != 1 || !match(d.pair, bearer(r)) || pairHash(id) != d.pair {
		http.Error(w, "unavailable", 403)
		return
	}
	if r.Method == "POST" {
		var op struct{ ID, Action string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 512)).Decode(&op) != nil {
			http.Error(w, "invalid request", 400)
			return
		}
		g, ok := grants[op.ID]
		if !ok || g.Device != id || g.Pair != d.pair {
			http.Error(w, "unknown request", 404)
			return
		}
		if decide(op.ID, op.Action) != nil {
			http.Error(w, "refresh required", 409)
			return
		}
		log.Printf("device decision device=%s id=%s state=%s", id, g.ID, grants[g.ID].State)
	}
	rows := []fields{}
	for _, g := range grants {
		if g.Device != id || g.Pair != d.pair {
			continue
		}
		phase := g.phase()
		if phase != "pending" && phase != "approved" && phase != "active" {
			continue
		}
		rows = append(rows, fields{"id": g.ID, "agent": g.Agent, "purpose": g.Purpose, "tools": g.Tools, "state": phase, "until": g.Until, "canApprove": phase == "pending" && g.ApprovalBlock() == ""})
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		if (a["state"] == "pending") != (b["state"] == "pending") {
			return a["state"] == "pending"
		}
		return a["until"].(int64) < b["until"].(int64)
	})
	jsonOut(w, 200, fields{"device": id, "requests": rows})
}
