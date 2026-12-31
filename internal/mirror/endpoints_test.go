package mirror

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

// RunEndpoints 在目标子路径下镜像，并在未提供 NewDstFs 时自动在同一子路径下建回收站。
func TestRunEndpoints_SubPathAndTrash(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays = 30
	f.options.NewDstFs = nil
	writeFile(t, f.srcDir, "a.txt", "new")
	writeFile(t, f.dstDir, "sub/a.txt", "old-longer")
	writeFile(t, f.dstDir, "sub/gone.txt", "bye")

	src := endpoint.Endpoint{ID: "src-" + filepath.Base(filepath.Dir(f.srcDir)), Name: "src", Kind: endpoint.KindLocal, Path: f.srcDir}
	res := RunEndpoints(context.Background(), src, "", f.dstEp, "sub", f.options, nil)
	if res.Status != StatusSuccess {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	if got, ok := readFile(t, f.dstDir, "sub/a.txt"); !ok || got != "new" {
		t.Errorf("sub/a.txt = %q, %v; want new", got, ok)
	}
	if _, ok := readFile(t, f.dstDir, "sub/gone.txt"); ok {
		t.Error("sub/gone.txt still in dst")
	}
	if got, ok := readFile(t, f.dstDir, "sub/.starfilesync-trash/2026-12-08/gone.txt"); !ok || got != "bye" {
		t.Errorf("trash copy missing: ok=%v got=%q", ok, got)
	}
}

// 源端点无法打开时返回 failed，不触碰目标。
func TestRunEndpoints_BadSourceFails(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.dstDir, "keep.txt", "x")
	bad := endpoint.Endpoint{ID: "bad", Name: "bad", Kind: "nosuchbackend"}
	res := RunEndpoints(context.Background(), bad, "", f.dstEp, "", f.options, nil)
	if res.Status != StatusFailed || res.Err == nil {
		t.Fatalf("status=%q err=%v, want failed", res.Status, res.Err)
	}
	if _, ok := readFile(t, f.dstDir, "keep.txt"); !ok {
		t.Error("dst touched")
	}
}
