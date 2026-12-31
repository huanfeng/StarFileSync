package api

import (
	"os"
	"path/filepath"
	"testing"
)

func TestAPI_RestoreTrash(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, root := e.localEndpoint()
	src := t.TempDir()
	put := func(p, s string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put(filepath.Join(root, "m", ".starfilesync-trash", "2026-12-30", "d", "a.txt"), "old")
	var task testTask
	e.call("POST", "/api/tasks", mirrorTask("m", src, mt(ep, "m")), 201, &task)
	url := "/api/tasks/" + task.ID + "/trash/restore"
	req := func(kv ...any) map[string]any {
		m := map[string]any{"endpointId": ep, "subPath": "/m/", "day": "2026-12-30", "path": "d"}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	var res struct{ Files, Skipped, Failed int }
	e.call("POST", url, req(), 200, &res)
	if b, err := os.ReadFile(filepath.Join(src, "d", "a.txt")); err != nil || string(b) != "old" || res.Files != 1 {
		t.Fatalf("还原到源目录：%+v %q %v", res, b, err)
	}
	e.call("POST", url, req(), 200, &res)
	if res.Files != 0 || res.Skipped != 1 {
		t.Fatalf("重复还原应跳过：%+v", res)
	}
	other := t.TempDir()
	e.call("POST", url, req("destDir", other, "path", ""), 200, &res)
	if _, err := os.Stat(filepath.Join(other, "d", "a.txt")); err != nil {
		t.Fatal(err)
	}

	e.call("POST", url, req("path", "../../../secret"), 404, nil)
	e.call("POST", url, req("day", "2026-12-29"), 404, nil)
	e.call("POST", url, req("day", ".."), 404, nil)
	e.call("POST", url, req("destDir", "relative"), 400, nil)
	e.call("POST", url, req("subPath", "别处"), 400, nil)
	e.call("POST", "/api/tasks/nope/trash/restore", req(), 404, nil)

	r1, _ := e.repo(ep, "repo", "pw")
	var b testTask
	e.call("POST", "/api/tasks", map[string]any{"name": "b", "sourcePath": src, "targetRepoIds": []string{r1.ID},
		"schedule": map[string]any{"kind": "manual"}, "enabled": true}, 201, &b)
	e.call("POST", "/api/tasks/"+b.ID+"/trash/restore", req(), 400, nil)
}
