package api

import (
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
)

func TestAPI_Info(t *testing.T) {
	e := newEnv(t)
	e.deps.Version, e.deps.DataDir, e.deps.InDocker = "v1.2.3", "/data", true
	s := New(e.deps)
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	e.srv = srv
	e.setup()
	var info map[string]any
	e.call("GET", "/api/info", nil, 200, &info)
	want := map[string]any{"version": "v1.2.3", "nodeName": "node", "dataDir": "/data", "inDocker": true, "goVersion": runtime.Version()}
	for k, v := range want {
		if info[k] != v {
			t.Errorf("info[%s] = %v, want %v", k, info[k], v)
		}
	}
}

func TestAPI_InfoRequiresLogin(t *testing.T) {
	e := newEnv(t)
	e.call("GET", "/api/info", nil, 401, nil)
	e.call("GET", "/api/settings", nil, 401, nil)
}

func TestAPI_SettingsNodeName(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var got struct{ NodeName string }
	e.call("GET", "/api/settings", nil, 200, &got)
	if got.NodeName != "node" {
		t.Fatalf("default nodeName = %q", got.NodeName)
	}
	e.call("PUT", "/api/settings", map[string]any{"nodeName": "  nas-1 "}, 200, &got)
	if got.NodeName != "nas-1" {
		t.Fatalf("PUT nodeName = %q", got.NodeName)
	}
	e.call("GET", "/api/settings", nil, 200, &got)
	var info struct{ NodeName string }
	e.call("GET", "/api/info", nil, 200, &info)
	if got.NodeName != "nas-1" || info.NodeName != "nas-1" {
		t.Fatalf("settings=%q info=%q", got.NodeName, info.NodeName)
	}
	e.call("PUT", "/api/settings", map[string]any{"nodeName": "   "}, 400, nil)
	// 同一 store 新建 Server 后仍为新值。
	srv := httptest.NewServer(New(e.deps).Handler())
	defer srv.Close()
	e.srv = srv
	e.call("POST", "/api/login", map[string]any{"password": "admin-pass-1"}, 200, nil)
	e.call("GET", "/api/info", nil, 200, &info)
	if info.NodeName != "nas-1" {
		t.Fatalf("after restart nodeName = %q", info.NodeName)
	}
}

func TestAPI_ChangePassword(t *testing.T) {
	e := newEnv(t)
	e.setup()
	// 另一个会话
	other := &http.Client{}
	other.Jar, _ = cookiejar.New(nil)
	resp := mustPost(t, other, e.srv.URL+"/api/login", `{"password":"admin-pass-1"}`)
	if resp != 200 {
		t.Fatalf("other login = %d", resp)
	}
	e.call("POST", "/api/settings/password", map[string]any{"old": "bad", "new": "new-pass-123"}, 400, nil)
	e.call("POST", "/api/settings/password", map[string]any{"old": "admin-pass-1", "new": "short"}, 400, nil)
	e.call("POST", "/api/settings/password", map[string]any{"old": "admin-pass-1", "new": "new-pass-123"}, 200, nil)
	e.call("GET", "/api/endpoints", nil, 200, nil)
	r, err := other.Get(e.srv.URL + "/api/endpoints")
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	if r.StatusCode != 401 {
		t.Fatalf("other session = %d, want 401", r.StatusCode)
	}
	e.call("POST", "/api/logout", nil, 204, nil)
	e.call("POST", "/api/login", map[string]any{"password": "admin-pass-1"}, 401, nil)
	e.call("POST", "/api/login", map[string]any{"password": "new-pass-123"}, 200, nil)
}

func mustPost(t *testing.T, c *http.Client, url, body string) int {
	t.Helper()
	r, err := c.Post(url, "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	r.Body.Close()
	return r.StatusCode
}

func TestAPI_LoginRemember(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for _, tc := range []struct {
		remember bool
		want     string
	}{{true, "Max-Age=2592000"}, {false, "Max-Age=604800"}} {
		code, _, hdr := e.do("POST", "/api/login", map[string]any{"password": "admin-pass-1", "remember": tc.remember})
		if code != 200 {
			t.Fatalf("login = %d", code)
		}
		if c := hdr.Get("Set-Cookie"); !strings.Contains(c, tc.want) {
			t.Errorf("remember=%v cookie = %q, want %s", tc.remember, c, tc.want)
		}
	}
}

func TestAPI_ChangePasswordLockout(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for i := 0; i < maxFailures; i++ {
		e.call("POST", "/api/settings/password", map[string]any{"old": "bad", "new": "new-pass-123"}, 400, nil)
	}
	// 已锁定：即使旧密码正确也返回 429，且登录同样被锁。
	e.call("POST", "/api/settings/password", map[string]any{"old": "admin-pass-1", "new": "new-pass-123"}, 429, nil)
	e.call("POST", "/api/login", map[string]any{"password": "admin-pass-1"}, 429, nil)
}

func TestAPI_SettingsNodeNameValidation(t *testing.T) {
	e := newEnv(t)
	e.setup()
	for _, bad := range []string{"", "   ", strings.Repeat("a", 65), "a@b", "a:b", "a/b"} {
		e.call("PUT", "/api/settings", map[string]string{"nodeName": bad}, 400, nil)
	}
	e.call("PUT", "/api/settings", map[string]string{"nodeName": strings.Repeat("好", 64)}, 200, nil)
}
