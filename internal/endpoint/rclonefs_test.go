package endpoint

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/config/obscure"
)

func TestNewFs_Local(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "hello.txt"), []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := NewFs(context.Background(), Endpoint{ID: "1", Name: "l", Kind: KindLocal, Path: dir}, "")
	if err != nil {
		t.Fatal(err)
	}
	entries, err := f.List(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, e := range entries {
		if e.Remote() == "hello.txt" {
			found = true
		}
	}
	if !found {
		t.Fatalf("hello.txt not listed: %v", entries)
	}
	var _ fs.Fs = f
}

func TestNewFs_SubPath(t *testing.T) {
	dir := t.TempDir()
	f, err := NewFs(context.Background(), Endpoint{ID: "1", Name: "l", Kind: KindLocal, Path: dir}, "a/b")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(filepath.ToSlash(f.Root()), "a/b") {
		t.Fatalf("root = %q", f.Root())
	}
}

func TestNewFs_PasswordObscured(t *testing.T) {
	var got configmap.Simple
	newFsHook = func(name, root string, m configmap.Simple) { got = m }
	defer func() { newFsHook = nil }()

	e := Endpoint{ID: "w", Name: "dav", Kind: KindWebDAV, Path: "backup",
		Params:  map[string]string{"url": "http://127.0.0.1:1/dav", "user": "u"},
		Secrets: map[string]string{"pass": "s3cret"}}
	_, _ = NewFs(context.Background(), e, "") // 连接失败无所谓，只检查传入的配置
	if got == nil {
		t.Fatal("hook not called")
	}
	if got["pass"] == "" || got["pass"] == "s3cret" {
		t.Fatalf("pass not obscured: %q", got["pass"])
	}
	if obscure.MustReveal(got["pass"]) != "s3cret" {
		t.Fatal("obscured pass does not reveal to original")
	}
	if got["url"] != "http://127.0.0.1:1/dav" {
		t.Fatalf("url = %q", got["url"])
	}
}

func TestProbe_LocalMissingDir(t *testing.T) {
	e := Endpoint{ID: "1", Name: "my-missing", Kind: KindLocal, Path: filepath.Join(t.TempDir(), "nope")}
	err := Probe(context.Background(), e)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "my-missing") {
		t.Fatalf("error lacks endpoint name: %v", err)
	}
}
