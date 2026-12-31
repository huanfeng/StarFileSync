package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/huanfeng/starfilesync/internal/store"
)

const (
	cookieName     = "starfilesync_session"
	sessionTTL     = 7 * 24 * time.Hour  // 不保持登录
	rememberTTL    = 30 * 24 * time.Hour // 保持登录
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
	inFlight  int // 已预占名额、尚未出结果的登录尝试
	lockUntil time.Time
	setupMu   sync.Mutex
}

func newAuthState(now func() time.Time) *authState {
	return &authState{now: now, sessions: map[string]time.Time{}}
}

func (a *authState) newSession(ttl time.Duration) (string, time.Time) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic("api: crypto/rand: " + err.Error())
	}
	tok := hex.EncodeToString(b)
	exp := a.now().Add(ttl)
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

// dropOthers 删除除 keep 外的所有会话。
func (a *authState) dropOthers(keep string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	for k := range a.sessions {
		if k != keep {
			delete(a.sessions, k)
		}
	}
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

// tryBegin 在 bcrypt 之前原子地预占一次尝试名额：锁定期内，或已记录失败数加在途尝试数达到上限时返回 false。
// 这样并发请求最多只有 maxFailures 次猜测机会。成功预占后必须调用 fail 或 succeed 之一释放名额。
func (a *authState) tryBegin() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.now().Before(a.lockUntil) || a.failures+a.inFlight >= maxFailures {
		return false
	}
	a.inFlight++
	return true
}

// release 释放未产生结果（既非失败也非成功）的预占名额。
func (a *authState) release() {
	a.mu.Lock()
	a.inFlight--
	a.mu.Unlock()
}

func (a *authState) fail() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.inFlight--
	a.failures++
	if a.failures >= maxFailures {
		a.lockUntil = a.now().Add(lockDuration)
		a.failures = 0
	}
}

func (a *authState) succeed() {
	a.mu.Lock()
	a.inFlight--
	a.failures = 0
	a.mu.Unlock()
}

func (s *Server) setCookie(w http.ResponseWriter, tok string, exp time.Time) {
	http.SetCookie(w, &http.Cookie{
		Name: cookieName, Value: tok, Path: "/", Expires: exp,
		MaxAge:   int(exp.Sub(s.auth.now()).Round(time.Second) / time.Second),
		HttpOnly: true, SameSite: http.SameSiteStrictMode,
	})
}

func (s *Server) requireLogin(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if s.localTokenOK(r) {
			h(w, r)
			return
		}
		c, err := r.Cookie(cookieName)
		if err != nil || !s.auth.valid(c.Value) {
			writeError(w, http.StatusUnauthorized, "login required")
			return
		}
		h(w, r)
	}
}

// localTokenOK 判断请求是否带有正确的本机令牌：Authorization: Bearer <token>、来源为回环地址、
// 令牌常量时间比较一致。令牌错误不计入登录失败锁定，调用方按无会话处理（401）。
func (s *Server) localTokenOK(r *http.Request) bool {
	if s.d.LocalToken == "" {
		return false
	}
	const prefix = "Bearer "
	h := r.Header.Get("Authorization")
	if len(h) <= len(prefix) || !strings.EqualFold(h[:len(prefix)], prefix) {
		return false
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(h[len(prefix):]), []byte(s.d.LocalToken)) == 1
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

func storeAdminPassword(ctx context.Context, st *store.Store, pw string) error {
	if len(pw) < minPasswordLen || len(pw) > maxPasswordLen {
		return badf("password must be %d-%d bytes", minPasswordLen, maxPasswordLen)
	}
	h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	return st.SetSetting(ctx, adminHashKey, string(h))
}

// EnsureAdmin 在尚未设置管理员时用 pw 完成初始化，返回是否写入。已设置过则不改动：
// 用户在界面里改过的密码不会被环境变量里的旧值覆盖。
// 服务器部署靠它避免「首个访问者设置密码」的窗口。
func EnsureAdmin(ctx context.Context, st *store.Store, pw string) (bool, error) {
	if pw == "" {
		return false, nil
	}
	if _, err := st.GetSetting(ctx, adminHashKey); err == nil {
		return false, nil
	} else if !errors.Is(err, store.ErrNotFound) {
		return false, err
	}
	if err := storeAdminPassword(ctx, st, pw); err != nil {
		return false, fmt.Errorf("预设的管理员初始密码: %w", err)
	}
	return true, nil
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
	if err := storeAdminPassword(r.Context(), s.d.Store, req.Password); err != nil {
		writeErr(w, err)
		return
	}
	tok, exp := s.auth.newSession(sessionTTL)
	s.setCookie(w, tok, exp)
	writeJSON(w, 200, map[string]bool{"ok": true})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Password string `json:"password"`
		Remember bool   `json:"remember"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if !s.auth.tryBegin() {
		w.Header().Set("Retry-After", "30")
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	hash, err := s.adminHash(r)
	if err != nil {
		s.auth.release()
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
	ttl := sessionTTL
	if req.Remember {
		ttl = rememberTTL
	}
	tok, exp := s.auth.newSession(ttl)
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
