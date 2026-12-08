package webui

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

func get(h http.Handler, p string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest("GET", p, nil))
	return rec
}

func TestWebUI_SPAFallback(t *testing.T) {
	h := handlerFor(fstest.MapFS{
		"index.html":  {Data: []byte("<html>INDEX</html>")},
		"assets/a.js": {Data: []byte("console.log(1)")},
	})
	if rec := get(h, "/tasks/abc"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "INDEX") {
		t.Fatalf("SPA 回退失败: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(h, "/assets/a.js"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "console.log") {
		t.Fatalf("静态文件失败: %d %q", rec.Code, rec.Body.String())
	}
	rec := get(h, "/api/nope")
	if rec.Code != 404 || !strings.Contains(rec.Header().Get("Content-Type"), "json") || strings.Contains(rec.Body.String(), "INDEX") {
		t.Fatalf("/api/nope 应为 404 JSON: %d %q", rec.Code, rec.Body.String())
	}
}

func TestWebUI_NotBuilt(t *testing.T) {
	h := handlerFor(fstest.MapFS{".keep": {}})
	if rec := get(h, "/"); rec.Code != 200 || !strings.Contains(rec.Body.String(), "make web") {
		t.Fatalf("未构建提示缺失: %d %q", rec.Code, rec.Body.String())
	}
	if rec := get(h, "/api/x"); rec.Code != 404 {
		t.Fatalf("api 应 404: %d", rec.Code)
	}
}
