package backup

import (
	"context"
	"io"
	"os"
	"path"
	"path/filepath"
	"testing"

	"github.com/kopia/kopia/fs"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// newLocalRemote 返回 rclone local 后端上 dir 对应的 kopia 目录。
func newLocalRemote(t *testing.T, dir string) fs.Directory {
	t.Helper()
	f, err := endpoint.NewFs(context.Background(), endpoint.Endpoint{ID: "src", Name: "src", Kind: endpoint.KindLocal, Path: dir}, "")
	if err != nil {
		t.Fatalf("NewFs: %v", err)
	}
	return NewRemoteEntry(context.Background(), f, "root")
}

func TestRemoteEntry_Iterate(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "aaa")
	writeFile(t, filepath.Join(src, "sub", "b.txt"), "bbbbbb")
	writeFile(t, filepath.Join(src, "sub", "deep", "c.txt"), "c")
	if err := os.MkdirAll(filepath.Join(src, "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}

	root := newLocalRemote(t, src)
	if root.Name() != "root" || !root.IsDir() {
		t.Fatalf("root Name/IsDir = %q/%v", root.Name(), root.IsDir())
	}
	seen := map[string]bool{}
	var walk func(d fs.Directory, rel string)
	walk = func(d fs.Directory, rel string) {
		err := fs.IterateEntries(ctx, d, func(_ context.Context, e fs.Entry) error {
			p := path.Join(rel, e.Name())
			seen[p] = true
			fi, err := os.Stat(filepath.Join(src, filepath.FromSlash(p)))
			if err != nil {
				t.Fatalf("stat %s: %v", p, err)
			}
			if e.IsDir() != fi.IsDir() {
				t.Errorf("%s IsDir = %v, want %v", p, e.IsDir(), fi.IsDir())
			}
			if sub, ok := e.(fs.Directory); ok {
				walk(sub, p)
				return nil
			}
			if e.Size() != fi.Size() {
				t.Errorf("%s Size = %d, want %d", p, e.Size(), fi.Size())
			}
			if !e.ModTime().Equal(fi.ModTime()) {
				t.Errorf("%s ModTime = %v, want %v", p, e.ModTime(), fi.ModTime())
			}
			f, ok := e.(fs.File)
			if !ok {
				t.Fatalf("%s is not fs.File (%T)", p, e)
			}
			r, err := f.Open(ctx)
			if err != nil {
				t.Fatalf("open %s: %v", p, err)
			}
			defer r.Close()
			got, err := io.ReadAll(r)
			if err != nil {
				t.Fatalf("read %s: %v", p, err)
			}
			want, _ := os.ReadFile(filepath.Join(src, filepath.FromSlash(p)))
			if string(got) != string(want) {
				t.Errorf("%s content = %q, want %q", p, got, want)
			}
			return nil
		})
		if err != nil {
			t.Fatalf("iterate %q: %v", rel, err)
		}
	}
	walk(root, "")
	for _, p := range []string{"a.txt", "sub", "sub/b.txt", "sub/deep", "sub/deep/c.txt", "emptydir"} {
		if !seen[p] {
			t.Errorf("missing %s; seen %v", p, seen)
		}
	}
	if len(seen) != 6 {
		t.Errorf("seen %d entries, want 6: %v", len(seen), seen)
	}
	if c, err := root.Child(ctx, "a.txt"); err != nil || c.Size() != 3 {
		t.Errorf("Child(a.txt) = %v, %v", c, err)
	}
	if _, err := root.Child(ctx, "nope"); err == nil {
		t.Error("Child(nope) err = nil")
	}
}

func TestRemoteEntry_Seek(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "f.txt"), "0123456789")
	e, err := newLocalRemote(t, src).Child(ctx, "f.txt")
	if err != nil {
		t.Fatalf("Child: %v", err)
	}
	r, err := e.(fs.File).Open(ctx)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer r.Close()
	buf := make([]byte, 2)
	if _, err := io.ReadFull(r, buf); err != nil || string(buf) != "01" {
		t.Fatalf("first read = %q, %v", buf, err)
	}
	if pos, err := r.Seek(6, io.SeekStart); err != nil || pos != 6 {
		t.Fatalf("Seek = %d, %v", pos, err)
	}
	rest, err := io.ReadAll(r)
	if err != nil || string(rest) != "6789" {
		t.Fatalf("after seek = %q, %v", rest, err)
	}
	if pos, err := r.Seek(0, io.SeekCurrent); err != nil || pos != 10 {
		t.Errorf("Seek(0, Current) = %d, %v", pos, err)
	}
	if ent, err := r.Entry(); err != nil || ent.Name() != "f.txt" {
		t.Errorf("Entry = %v, %v", ent, err)
	}
}
