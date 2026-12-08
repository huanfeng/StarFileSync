package endpoint

import (
	"context"
	"os"
	"path/filepath"
	"slices"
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

// 根目录不存在但父目录可列出：成功并给出提示（首次使用时会自动创建）。
func TestProbe_LocalMissingDirParentExists(t *testing.T) {
	e := Endpoint{ID: "1", Name: "my-missing", Kind: KindLocal, Path: filepath.Join(t.TempDir(), "nope")}
	note, err := Probe(context.Background(), e)
	if err != nil {
		t.Fatalf("Probe: %v", err)
	}
	if !strings.Contains(note, "首次使用时会自动创建") {
		t.Fatalf("note=%q", note)
	}
}

// 存在的目录没有提示。
func TestProbe_LocalExistingNoNote(t *testing.T) {
	e := Endpoint{ID: "1", Name: "ok", Kind: KindLocal, Path: t.TempDir()}
	note, err := Probe(context.Background(), e)
	if err != nil || note != "" {
		t.Fatalf("note=%q err=%v", note, err)
	}
}

// 父目录也不存在：仍报错（本机只看直接父目录，避免拼错的路径被当成可用）。
func TestProbe_LocalGrandparentMissingFails(t *testing.T) {
	e := Endpoint{ID: "1", Name: "my-missing", Kind: KindLocal, Path: filepath.Join(t.TempDir(), "a", "b")}
	_, err := Probe(context.Background(), e)
	if err == nil {
		t.Fatal("expected error")
	}
	if !strings.Contains(err.Error(), "my-missing") {
		t.Fatalf("error lacks endpoint name: %v", err)
	}
}

// 不可达/认证失败等非「目录不存在」的错误不向上探测，原样报错。
func TestProbe_UnreachableStillFails(t *testing.T) {
	e := Endpoint{ID: "w", Name: "dav", Kind: KindWebDAV, Path: "a/b",
		Params: map[string]string{"url": "http://127.0.0.1:1/dav"}}
	if _, err := Probe(context.Background(), e); err == nil {
		t.Fatal("expected error")
	}
}

func TestAncestors(t *testing.T) {
	cases := []struct {
		e    Endpoint
		want []string
	}{
		{Endpoint{Kind: KindSMB, Path: "Public/a/b"}, []string{"Public/a", "Public"}},
		{Endpoint{Kind: KindSMB, Path: "Public"}, nil},
		{Endpoint{Kind: KindS3, Path: "bkt/p/q"}, []string{"bkt/p", "bkt"}},
		{Endpoint{Kind: KindWebDAV, Path: "a/b"}, []string{"a", ""}},
		{Endpoint{Kind: KindWebDAV, Path: "base"}, []string{""}},
		{Endpoint{Kind: KindWebDAV, Path: ""}, nil},
	}
	for _, c := range cases {
		if got := ancestors(c.e); !slices.Equal(got, c.want) {
			t.Errorf("ancestors(%v %q) = %q, want %q", c.e.Kind, c.e.Path, got, c.want)
		}
	}
}
