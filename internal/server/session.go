package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"
)

const sessionCookie = "mediaflow_session"
const sessionLifetime = 12 * time.Hour

type loginState struct {
	mu       sync.Mutex
	sessions map[string]time.Time
	peers    map[string]string
	attempts map[string]attempt
	checking int
}

type attempt struct {
	count int
	until time.Time
}

func (s *loginState) valid(r *http.Request) bool {
	c, err := r.Cookie(sessionCookie)
	if err != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return time.Now().Before(s.sessions[c.Value])
}

func (s *loginState) begin(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if s.attempts == nil {
		s.attempts = make(map[string]attempt)
	}
	for peer, a := range s.attempts {
		if !now.Before(a.until) {
			delete(s.attempts, peer)
		}
	}
	a := s.attempts[ip]
	if s.checking >= 3 || a.count >= 6 || len(s.attempts) >= 1024 && a.count == 0 {
		return false
	}
	s.checking++
	if a.count == 0 {
		a.until = now.Add(time.Minute)
	}
	a.count++
	s.attempts[ip] = a
	return true
}

func (s *loginState) finish(ip, token string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.checking--
	if token == "" {
		return
	}
	delete(s.attempts, ip)
	now := time.Now()
	if s.sessions == nil {
		s.sessions = make(map[string]time.Time)
	}
	if s.peers == nil {
		s.peers = map[string]string{}
	}
	var first string
	earliest := now.Add(sessionLifetime)
	for key, expires := range s.sessions {
		if !now.Before(expires) {
			delete(s.sessions, key)
			delete(s.peers, key)
			continue
		}
		if first == "" || expires.Before(earliest) {
			first, earliest = key, expires
		}
	}
	if len(s.sessions) >= 64 {
		delete(s.sessions, first)
		delete(s.peers, first)
	}
	s.sessions[token] = now.Add(sessionLifetime)
	s.peers[token] = ip
}

func (a *App) login(w http.ResponseWriter, r *http.Request) {
	if !a.cfg.LANEnabled {
		fail(w, 409, errors.New("当前仅限本机访问，无需登录"))
		return
	}
	var in struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if !decode(w, r, &in) {
		return
	}
	ip := peerIP(r).String()
	if !a.auth.begin(ip) {
		w.Header().Set("Retry-After", "60")
		fail(w, 429, errors.New("登录尝试过多，请稍后再试"))
		return
	}
	var token string
	defer func() { a.auth.finish(ip, token) }()
	key := []byte(a.cfg.LANKey)
	valid := false
	if len(key) == 32 {
		// The preceding release issued a random hexadecimal LAN password.
		valid = subtle.ConstantTimeCompare(key, []byte(in.Password)) == 1
	} else if len(in.Password) <= 72 {
		valid = bcrypt.CompareHashAndPassword(key, []byte(in.Password)) == nil
	}
	if !valid || in.Username != "admin" {
		fail(w, 401, errors.New("用户名或密码错误"))
		return
	}
	var secret [32]byte
	if _, err := rand.Read(secret[:]); err != nil {
		fail(w, 500, errors.New("无法创建登录会话"))
		return
	}
	token = hex.EncodeToString(secret[:])
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", MaxAge: int(sessionLifetime.Seconds()), HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	respond(w, 200, object{"ok": true})
}

func (a *App) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(sessionCookie); err == nil {
		a.auth.mu.Lock()
		delete(a.auth.sessions, c.Value)
		delete(a.auth.peers, c.Value)
		a.auth.mu.Unlock()
	}
	http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteStrictMode, Secure: r.TLS != nil})
	respond(w, 200, object{"ok": true})
}
