package main

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"golang.org/x/crypto/bcrypt"
	"html/template"
	"net/http"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

var page = template.Must(template.New("devices.html").Funcs(template.FuncMap{"toolLabel": func(t string) string { return catalog[t] }}).ParseFiles("devices.html"))
var sessions = map[string]time.Time{}
var guard sync.Mutex
var publicIP string
var loginHash []byte
var loginUser string

type row struct {
	Tools  []string
	ID     string
	Online bool
	Seen   string
}
type screen struct {
	Nonce         string
	Refresh       int64
	Grants        []grant
	Logged        bool
	Code, Message string
	Devices       []row
}

func randomKey() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

func dashboard(w http.ResponseWriter, r *http.Request) {
	nonce := randomKey()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'nonce-"+nonce+"'; connect-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if r.Method != "GET" && (r.Method != "POST" || r.Header.Get("Origin") != "https://device.qiaoidea.site") {
		http.Error(w, "Forbidden", 403)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 2048)
	data := screen{Nonce: nonce, Refresh: time.Now().UnixNano()}
	guard.Lock()
	defer guard.Unlock()
	for key, expiry := range sessions {
		if time.Now().After(expiry) {
			delete(sessions, key)
		}
	}
	cookie, _ := r.Cookie("__Host-zafiro")
	if cookie != nil {
		_, data.Logged = sessions[cookie.Value]
	}
	if r.Method == "POST" {
		action := r.PostFormValue("action")
		if !data.Logged && action != "login" && action != "logout" {
			data.Message = "登录已失效，本次操作未执行。请重新登录后再次确认。"
			w.WriteHeader(http.StatusForbidden)
			page.Execute(w, data)
			return
		}
		switch action {
		case "login":
			password := []byte(r.PostFormValue("password"))
			if bcrypt.CompareHashAndPassword(loginHash, password) != nil || r.PostFormValue("username") != loginUser {
				data.Message = "用户名或密码不正确"
				w.WriteHeader(401)
				break
			}
			key := randomKey()
			sessions[key] = time.Now().Add(8 * time.Hour)
			http.SetCookie(w, &http.Cookie{Name: "__Host-zafiro", Value: key, Path: "/", HttpOnly: true, Secure: true, SameSite: http.SameSiteStrictMode, MaxAge: 28800})
			http.Redirect(w, r, "/devices/", 303)
			return
		case "logout":
			if cookie != nil {
				delete(sessions, cookie.Value)
			}
			http.Redirect(w, r, "/devices/", 303)
			return
		case "approve", "deny", "withdraw":
			requestID := r.PostFormValue("request")
			if err := decide(requestID, action); err != nil {
				data.Message = "操作未完成，请核对申请的最新状态。"
				if action == "approve" {
					if reason := grants[requestID].ApprovalBlock(); reason != "" {
						data.Message = reason
					}
				}
				w.WriteHeader(http.StatusConflict)
				break
			}
			http.Redirect(w, r, "/devices/#agents", 303)
			return
		case "add", "revoke":
			id := strings.TrimSpace(r.PostFormValue("id"))
			if !validID.MatchString(id) {
				data.Message = "设备 ID 仅支持 1–24 位小写字母、数字或下划线"
				break
			}
			path := "devices/" + id
			if r.PostFormValue("action") == "add" {
				f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
				if err != nil {
					data.Message = "设备已存在或无法创建"
					break
				}
				key := randomKey()
				hash := sha256.Sum256([]byte(key))
				_, err = f.Write(hash[:])
				closeErr := f.Close()
				if err != nil || closeErr != nil {
					os.Remove(path)
					http.Error(w, "Write failed", 500)
					return
				}
				data.Code = publicIP + ":" + id + ":" + key
			} else {
				if os.Remove(path) != nil {
					data.Message = "无法撤销"
					break
				}
				if v, ok := devices.Load(id); ok {
					v.(*device).ws.Close()
				}
				http.Redirect(w, r, "/devices/", 303)
				return
			}
		}
	}
	if data.Logged {
		for _, g := range grants {
			data.Grants = append(data.Grants, g)
		}
		sort.Slice(data.Grants, func(i, j int) bool { return data.Grants[i].Created > data.Grants[j].Created })
		files, _ := os.ReadDir("devices")
		for _, f := range files {
			if !validID.MatchString(f.Name()) {
				continue
			}
			v, ok := devices.Load(f.Name())
			line := row{ID: f.Name(), Tools: available(f.Name())}
			if ok {
				d := v.(*device)
				line.Online = d.ready.Load()

				line.Seen = time.Unix(d.seen.Load(), 0).UTC().Format("15:04:05 UTC")
			}
			data.Devices = append(data.Devices, line)
		}
	}
	if err := page.Execute(w, data); err != nil {
		return
	}
}
