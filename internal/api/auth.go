package api

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/huanfeng/wind-filesync/internal/store"
)

const (
	cookieName     = "wfs_session"
	sessionTTL     = 7 * 24 * time.Hour
	adminHashKey   = "admin_hash"
	maxFailures    = 5
	lockDuration   = 30 * time.Second
	minPasswordLen = 8
	maxPasswordLen = 72 // bcrypt 上限
)

type authState struct {
	now func() time.Time

	mu        sync.Mutex
	sessions  map[string]time.Time
	failures  int
	lockUntil time.Time
	setupMu   sync.Mutex
}

func newAuthState(now func() time.Time) *authState {
	return &authState{now: now, sessions: map[string]time.Time{}}
}

func (a *authState) newSession() (string, time.Time) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("api: crypto/rand: " + err.Error())
	}
	tok := hex.EncodeToString(b)
	exp := a.now().Add(sessionTTL)
	a.mu.Lock()
	defer a.mu.Unlock()
	for k, v := range a.sessions { // 顺带清理过期会话
		if a.now().After(v) {
			delete(a.sessions, k)
		}
	}
	a.sessions[tok] = exp
	return tok, exp
}

func (a *authState) valid(tok string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	exp, ok := a.sessions[tok]
	if ok && a.now().After(exp) {
		delete(a.sessions, tok)
		return false
	}
	return ok
}

func (a *authState) drop(tok string) {
	a.mu.Lock()
	delete(a.sessions, tok)
	a.mu.Unlock()
}

// locked 报告登录是否处于锁定期。
func (a *authState) locked() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.now().Before(a.lockUntil)
}

func (a *authState) fail() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.failures++
	if a.failures >= maxFailures {
		a.lockUntil = a.now().Add(lockDuration)
		a.failures = 0
	}
}

func (a *authState) succeed() {
	a.mu.Lock()
	a.failures = 0
	a.mu.Unlock()
}

func (s *Server) setCookie(w http.ResponseWriter, tok string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: tok, Path: "/", Expires: exp,
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) requireLogin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(cookieName)
		if err != nil || !s.auth.valid(c.Value) {
			writeError(w, http.StatusUnauthorized, "login required")
			return
		}
		h(w, r)
	}
}

type passwordReq struct {
	Password string `json:"password"`
}

func (s *Server) adminHash(r *http.Request) (string, error) {
	return s.d.Store.GetSetting(r.Context(), adminHashKey)
}

func (s *Server) handleSetupStatus(w http.ResponseWriter, r *http.Request) {
	_, err := s.adminHash(r)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"needsSetup": err != nil})
}

func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var req passwordReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	s.auth.setupMu.Lock()
	defer s.auth.setupMu.Unlock()
	if _, err := s.adminHash(r); err == nil {
		writeErr(w, &conflict{"administrator already set up"})
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		writeErr(w, err)
		return
	}
	if len(req.Password) < minPasswordLen || len(req.Password) > maxPasswordLen {
		writeErr(w, badf("password must be %d-%d bytes", minPasswordLen, maxPasswordLen))
		return
	}
	h, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Store.SetSetting(r.Context(), adminHashKey, string(h)); err != nil {
		writeErr(w, err)
		return
	}
	tok, exp := s.auth.newSession()
	s.setCookie(w, tok, exp)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req passwordReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if s.auth.locked() {
		w.Header().Set("Retry-After", "30")
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	hash, err := s.adminHash(r)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, http.StatusUnauthorized, "setup required")
			return
		}
		writeErr(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Password)) != nil {
		s.auth.fail()
		writeError(w, http.StatusUnauthorized, "wrong password")
		return
	}
	s.auth.succeed()
	tok, exp := s.auth.newSession()
	s.setCookie(w, tok, exp)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleLogout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie(cookieName); err == nil {
		s.auth.drop(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: cookieName, Value: "", Path: "/", MaxAge: -1,
		HttpOnly: true, SameSite: http.SameSiteStrictMode})
	w.WriteHeader(http.StatusNoContent)
}
