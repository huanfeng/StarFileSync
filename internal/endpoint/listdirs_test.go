package endpoint

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestListDirs_Local(t *testing.T) {
	dir := t.TempDir()
	for _, d := range []string{"a", "中文 目录"} {
		if err := os.Mkdir(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "f.txt"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := Endpoint{ID: "1", Name: "l", Kind: KindLocal, Path: dir}
	ctx := context.Background()

	names, truncated, err := ListDirs(ctx, e, "", 1000)
	if err != nil || truncated || !slices.Equal(names, []string{"a", "中文 目录"}) {
		t.Fatalf("ListDirs = %v %v %v", names, truncated, err)
	}
	names, truncated, err = ListDirs(ctx, e, "", 1)
	if err != nil || !truncated || !slices.Equal(names, []string{"a"}) {
		t.Fatalf("limit=1: %v %v %v", names, truncated, err)
	}
	if _, _, err = ListDirs(ctx, e, "不存在", 10); !errors.Is(err, ErrDirNotFound) {
		t.Fatalf("missing sub: err = %v", err)
	}
}

func TestFileExists_Local(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "k.f"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	e := Endpoint{ID: "1", Name: "l", Kind: KindLocal, Path: dir}
	ctx := context.Background()
	for _, c := range []struct {
		sub, name string
		want      bool
	}{{"", "k.f", true}, {"", "nope", false}, {"missing", "k.f", false}} {
		got, err := FileExists(ctx, e, c.sub, c.name)
		if err != nil || got != c.want {
			t.Errorf("FileExists(%q,%q) = %v %v, want %v", c.sub, c.name, got, err, c.want)
		}
	}
}
