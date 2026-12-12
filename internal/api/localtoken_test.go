package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const testLocalToken = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// bearerGet 在 e 的服务上以给定来源地址和 Authorization 头请求 GET /api/info。
func bearerGet(e *testEnv, remote, auth string) int {
	req := httptest.NewRequest("GET", "/api/info", nil)
	req.RemoteAddr = remote
	if auth != "" {
		req.Header.Set("Authorization", auth)
	}
	rec := httptest.NewRecorder()
	New(e.deps).Handler().ServeHTTP(rec, req)
	return rec.Code
}

func TestAPI_LocalToken(t *testing.T) {
	e := newEnv(t)
	good := "Bearer " + testLocalToken
	cases := []struct {
		name, remote, auth string
		want               int
	}{
		{"回环 IPv4 + 正确令牌", "127.0.0.1:5555", good, 200},
		{"回环 127.x 段 + 正确令牌", "127.5.6.7:5555", good, 200},
		{"回环 IPv6 + 正确令牌", "[::1]:5555", good, 200},
		{"错误令牌", "127.0.0.1:5555", "Bearer " + strings.Repeat("0", 64), 401},
		{"令牌长度不同", "127.0.0.1:5555", "Bearer short", 401},
		{"非回环来源 + 正确令牌", "192.168.1.5:1234", good, 401},
		{"非 Bearer 方案", "127.0.0.1:5555", "Basic " + testLocalToken, 401},
		{"无令牌无 cookie", "127.0.0.1:5555", "", 401},
	}
	for _, c := range cases {
		if got := bearerGet(e, c.remote, c.auth); got != c.want {
			t.Errorf("%s: status = %d, want %d", c.name, got, c.want)
		}
	}
}

func TestAPI_LocalTokenDisabledWhenEmpty(t *testing.T) {
	e := newEnv(t)
	e.deps.LocalToken = ""
	if got := bearerGet(e, "127.0.0.1:1", "Bearer "); got != 401 {
		t.Errorf("空令牌配置下 status = %d, want 401", got)
	}
}

func TestAPI_LocalTokenErrorsDoNotLockLogin(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for i := 0; i < maxFailures+2; i++ {
		bearerGet(e, "127.0.0.1:1", "Bearer "+strings.Repeat("1", 64))
	}
	e.call("POST", "/api/login", map[string]any{"password": "admin-pass-1"}, 200, nil)
}

func TestAPI_CookieStillWorks(t *testing.T) {
	e := newEnv(t)
	e.setup()
	code, _, _ := e.do("GET", "/api/info", nil)
	if code != http.StatusOK {
		t.Errorf("cookie 会话 status = %d", code)
	}
}
