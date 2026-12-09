package api

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/net/webdav"
)

// davServer 启动带 Basic 认证（u / pw）的 WebDAV 服务，目录为 t.TempDir()。
func davServer(t *testing.T, pw string) *httptest.Server {
	t.Helper()
	h := &webdav.Handler{FileSystem: webdav.Dir(t.TempDir()), LockSystem: webdav.NewMemLS()}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if u, p, ok := r.BasicAuth(); !ok || u != "u" || p != pw {
			w.Header().Set("WWW-Authenticate", `Basic realm="x"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func davReq(url, pass string) map[string]any {
	return map[string]any{"name": "dav", "kind": "webdav", "path": "",
		"params": map[string]string{"url": url, "user": "u", "vendor": "other"}, "secrets": map[string]string{"pass": pass}}
}

type testResp struct {
	OK    bool   `json:"ok"`
	Error string `json:"error"`
	Note  string `json:"note"`
}

func TestAPI_EndpointTest_Draft(t *testing.T) {
	e := newEnv(t)
	e.setup()
	root := t.TempDir()
	var r testResp
	e.call("POST", "/api/endpoints/test", map[string]any{"name": "l", "kind": "local", "path": root}, 200, &r)
	if !r.OK || r.Note != "" {
		t.Fatalf("existing dir: %+v", r)
	}
	r = testResp{}
	e.call("POST", "/api/endpoints/test", map[string]any{"name": "l", "kind": "local", "path": filepath.Join(root, "new")}, 200, &r)
	if !r.OK || r.Note == "" {
		t.Fatalf("missing dir with parent: %+v", r)
	}
}

func TestAPI_EndpointTest_ReuseSecretSameLocation(t *testing.T) {
	e := newEnv(t)
	e.setup()
	dav := davServer(t, "pw1")
	var created idResp
	e.call("POST", "/api/endpoints", davReq(dav.URL, "pw1"), 201, &created)

	req := davReq(dav.URL, "******")
	req["id"] = created.ID
	var r testResp
	e.call("POST", "/api/endpoints/test", req, 200, &r)
	if !r.OK {
		t.Fatalf("reuse secret: %+v", r)
	}
	// 没有 id 时 ****** 就是字面密码，认证失败
	delete(req, "id")
	r = testResp{}
	e.call("POST", "/api/endpoints/test", req, 200, &r)
	if r.OK {
		t.Fatalf("no id should not reuse: %+v", r)
	}
}

func TestAPI_EndpointDraft_LocationChangedNeedsSecret(t *testing.T) {
	e := newEnv(t)
	e.setup()
	dav := davServer(t, "pw1")
	other := davServer(t, "pw1")
	var created idResp
	e.call("POST", "/api/endpoints", davReq(dav.URL, "pw1"), 201, &created)

	req := davReq(other.URL, "******")
	req["id"] = created.ID
	const msg = "更改了连接位置，请重新填写密码"
	check := func(method, path string, body any) {
		t.Helper()
		code, b, _ := e.do(method, path, body)
		var er struct{ Error string }
		json.Unmarshal(b, &er)
		if code != 400 || !strings.Contains(er.Error, msg) {
			t.Errorf("%s %s = %d %s", method, path, code, b)
		}
	}
	check("POST", "/api/endpoints/test", req)
	check("POST", "/api/endpoints/browse", map[string]any{"endpoint": req, "path": ""})
	put := davReq(other.URL, "******") // PUT 请求体不带 id
	check("PUT", "/api/endpoints/"+created.ID, put)

	// 重新填写密码则放行
	req["secrets"] = map[string]string{"pass": "pw1"}
	var r testResp
	e.call("POST", "/api/endpoints/test", req, 200, &r)
	if !r.OK {
		t.Fatalf("explicit secret: %+v", r)
	}
}

type listing struct {
	Path    string `json:"path"`
	Entries []struct {
		Name string `json:"name"`
		Dir  bool   `json:"dir"`
	} `json:"entries"`
	Truncated bool   `json:"truncated"`
	NotFound  bool   `json:"notFound"`
	Error     string `json:"error"`
}

func TestAPI_EndpointBrowse_Saved(t *testing.T) {
	e := newEnv(t)
	e.setup()
	id, root := e.localEndpoint()
	for _, d := range []string{"x", "中文 目录"} {
		os.Mkdir(filepath.Join(root, d), 0o755)
	}
	os.WriteFile(filepath.Join(root, "f.txt"), []byte("1"), 0o600)

	code, b, _ := e.do("POST", "/api/endpoints/browse", map[string]any{"endpointId": id, "path": ""})
	want := `{"path":"","entries":[{"name":"x","dir":true},{"name":"中文 目录","dir":true}]}`
	if code != 200 || strings.TrimSpace(string(b)) != want {
		t.Fatalf("browse = %d %s", code, b)
	}
	// 子目录：中文与空格往返
	os.Mkdir(filepath.Join(root, "中文 目录", "子"), 0o755)
	var l listing
	e.call("POST", "/api/endpoints/browse", map[string]any{"endpointId": id, "path": "中文 目录"}, 200, &l)
	if l.Path != "中文 目录" || len(l.Entries) != 1 || l.Entries[0].Name != "子" {
		t.Fatalf("sub browse: %+v", l)
	}
	l = listing{}
	code, b, _ = e.do("POST", "/api/endpoints/browse", map[string]any{"endpointId": id, "path": "不存在"})
	if code != 200 {
		t.Fatalf("notfound = %d %s", code, b)
	}
	json.Unmarshal(b, &l)
	if !l.NotFound || l.Entries == nil || len(l.Entries) != 0 || !strings.Contains(string(b), `"entries":[]`) {
		t.Fatalf("notfound body: %s", b)
	}
	e.call("POST", "/api/endpoints/browse", map[string]any{"endpointId": "nope", "path": ""}, 404, nil)
}

func TestAPI_EndpointBrowse_DraftLocalAndRemote(t *testing.T) {
	e := newEnv(t)
	e.setup()
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "d1"), 0o755)
	var l listing
	// 本机草稿：path 为绝对路径
	e.call("POST", "/api/endpoints/browse", map[string]any{
		"endpoint": map[string]any{"name": "", "kind": "local", "path": ""}, "path": root}, 200, &l)
	if len(l.Entries) != 1 || l.Entries[0].Name != "d1" {
		t.Fatalf("draft local: %+v", l)
	}
	// WebDAV 草稿：根即 url
	dav := davServer(t, "pw1")
	os.Mkdir(filepath.Join(t.TempDir(), "unused"), 0o755)
	req := davReq(dav.URL, "pw1")
	l = listing{}
	e.call("POST", "/api/endpoints/browse", map[string]any{"endpoint": req, "path": ""}, 200, &l)
	if l.Error != "" {
		t.Fatalf("draft dav: %+v", l)
	}
	// 密码错误 → 200 + error
	l = listing{}
	e.call("POST", "/api/endpoints/browse", map[string]any{"endpoint": davReq(dav.URL, "bad"), "path": ""}, 200, &l)
	if l.Error == "" || l.Entries == nil {
		t.Fatalf("bad pass: %+v", l)
	}
}

func TestAPI_EndpointBrowse_BadRequest(t *testing.T) {
	e := newEnv(t)
	e.setup()
	id, _ := e.localEndpoint()
	e.call("POST", "/api/endpoints/browse", map[string]any{"path": ""}, 400, nil)
	e.call("POST", "/api/endpoints/browse", map[string]any{
		"endpointId": id, "endpoint": map[string]any{"name": "l", "kind": "local", "path": "/"}, "path": ""}, 400, nil)
}

// 草稿浏览不看 path：编辑存储位置时换了子路径仍能继续浏览。
func TestAPI_EndpointBrowse_DraftPathChangeKeepsSecret(t *testing.T) {
	e := newEnv(t)
	e.setup()
	dav := davServer(t, "pw1")
	var created idResp
	e.call("POST", "/api/endpoints", davReq(dav.URL, "pw1"), 201, &created)
	req := davReq(dav.URL, "******")
	req["id"] = created.ID
	req["path"] = "other/sub"
	var l listing
	e.call("POST", "/api/endpoints/browse", map[string]any{"endpoint": req, "path": ""}, 200, &l)
	if l.Error != "" {
		t.Fatalf("browse = %+v", l)
	}
	// test 仍按位置变化拒绝
	e.call("POST", "/api/endpoints/test", req, 400, nil)
}

func TestAPI_EndpointTest_EmptyNameOK(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var r testResp
	e.call("POST", "/api/endpoints/test", map[string]any{"name": "", "kind": "local", "path": t.TempDir()}, 200, &r)
	if !r.OK {
		t.Fatalf("test = %+v", r)
	}
}

// 被引用且改了位置：先 409，再谈秘密重填。
func TestAPI_EndpointPut_ReferencedLocationBefore400(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	if _, code := e.repo(ep, "r1", "pw"); code != 201 {
		t.Fatalf("repo = %d", code)
	}
	e.call("PUT", "/api/endpoints/"+ep, map[string]any{"name": "local", "kind": "local", "path": t.TempDir(),
		"secrets": map[string]string{"pass": "******"}}, 409, nil)
}
