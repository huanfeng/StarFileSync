package api

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type filesBody struct {
	Path    string `json:"path"`
	Entries []struct {
		Path    string  `json:"path"`
		Name    string  `json:"name"`
		Size    int64   `json:"size"`
		ModTime *string `json:"modTime"`
		IsDir   bool    `json:"isDir"`
	} `json:"entries"`
	Truncated  bool   `json:"truncated"`
	TotalFiles int64  `json:"totalFiles"`
	TotalDirs  int64  `json:"totalDirs"`
	TotalBytes int64  `json:"totalBytes"`
	NotFound   bool   `json:"notFound"`
	Error      string `json:"error"`
}

func TestAPI_EndpointFiles_Happy(t *testing.T) {
	e := newEnv(t)
	e.setup()
	id, root := e.localEndpoint()
	os.MkdirAll(filepath.Join(root, "d", "e"), 0o755)
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("123"), 0o600)
	os.WriteFile(filepath.Join(root, "d", "e", "f.txt"), []byte("12"), 0o600)

	var l filesBody
	e.call("GET", "/api/endpoints/"+id+"/files", nil, 200, &l)
	if len(l.Entries) != 2 || l.Entries[0].Path != "a.txt" || l.Entries[0].Size != 3 || l.Entries[0].ModTime == nil ||
		!l.Entries[1].IsDir || l.TotalFiles != 1 || l.TotalDirs != 1 || l.TotalBytes != 3 || l.Truncated {
		t.Fatalf("non-recursive: %+v", l)
	}
	l = filesBody{}
	e.call("GET", "/api/endpoints/"+id+"/files?recursive=true&limit=2", nil, 200, &l)
	if len(l.Entries) != 2 || !l.Truncated || l.TotalFiles != 2 || l.TotalDirs != 2 || l.TotalBytes != 5 {
		t.Fatalf("recursive+limit: %+v", l)
	}
	l = filesBody{}
	e.call("GET", "/api/endpoints/"+id+"/files?recursive=1&path=d", nil, 200, &l)
	if l.Path != "d" || len(l.Entries) != 2 || l.Entries[1].Path != "e/f.txt" || l.Entries[1].Name != "f.txt" {
		t.Fatalf("sub: %+v", l)
	}
}

func TestAPI_EndpointFiles_Errors(t *testing.T) {
	e := newEnv(t)
	e.setup()
	id, root := e.localEndpoint()
	e.call("GET", "/api/endpoints/nope/files", nil, 404, nil)
	for _, q := range []string{"limit=0", "limit=-1", "limit=abc", "recursive=maybe"} {
		e.call("GET", "/api/endpoints/"+id+"/files?"+q, nil, 400, nil)
	}
	code, b, _ := e.do("GET", "/api/endpoints/"+id+"/files?path=missing", nil)
	if code != 200 || !strings.Contains(string(b), `"notFound":true`) || !strings.Contains(string(b), `"entries":[]`) {
		t.Fatalf("notFound: %d %s", code, b)
	}
	// 路径逃逸被规整到端点根内，不会列出父目录
	os.WriteFile(filepath.Join(filepath.Dir(root), "outside-marker.txt"), []byte("x"), 0o600)
	os.WriteFile(filepath.Join(root, "in.txt"), []byte("x"), 0o600)
	var l filesBody
	e.call("GET", "/api/endpoints/"+id+"/files?path=../../..", nil, 200, &l)
	if l.Path != "" || len(l.Entries) != 1 || l.Entries[0].Path != "in.txt" {
		t.Fatalf("escape: %+v", l)
	}
	e.call("POST", "/api/logout", nil, 204, nil)
	e.call("GET", "/api/endpoints/"+id+"/files", nil, 401, nil)
}
