//go:build integration

package mirror

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/operations"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

// TestIntegration_SMBCaseOnlyRename：源里只改文件名大小写，镜像到不区分大小写的 SMB 后目标也要改名。
func TestIntegration_SMBCaseOnlyRename(t *testing.T) {
	h := os.Getenv("STARFILESYNC_IT_SMB_HOST")
	if h == "" {
		t.Skip("STARFILESYNC_IT_SMB_* not set")
	}
	params := map[string]string{"host": h, "user": os.Getenv("STARFILESYNC_IT_SMB_USER")}
	if p := os.Getenv("STARFILESYNC_IT_SMB_PORT"); p != "" {
		params["port"] = p
	}
	dstEp := endpoint.Endpoint{
		ID: "it-smb-mirror", Name: "it-smb", Kind: endpoint.KindSMB,
		Path:    fmt.Sprintf("%s/starfilesync-it-mirror-%d", os.Getenv("STARFILESYNC_IT_SMB_SHARE"), time.Now().UnixNano()),
		Params:  params,
		Secrets: map[string]string{"pass": os.Getenv("STARFILESYNC_IT_SMB_PASS")},
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	srcDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(srcDir, "CaseA.txt"), []byte("case"), 0o644); err != nil {
		t.Fatal(err)
	}
	src, err := endpoint.NewFs(ctx, endpoint.Endpoint{ID: "it-src", Name: "src", Kind: endpoint.KindLocal, Path: srcDir}, "")
	if err != nil {
		t.Fatal(err)
	}
	dst, err := endpoint.NewFs(ctx, dstEp, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := dst.Mkdir(ctx, ""); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = operations.Purge(context.Background(), dst, "") })
	if !dst.Features().CaseInsensitive {
		t.Skip("SMB target reports case-sensitive; nothing to test")
	}
	opt := Options{DeleteMinFiles: 50, DeleteRatio: 0.1}
	if r := Run(ctx, src, dst, opt, nil); r.Status != StatusSuccess {
		t.Fatalf("first run: %+v", r)
	}
	if err := os.Rename(filepath.Join(srcDir, "CaseA.txt"), filepath.Join(srcDir, "casea.txt")); err != nil {
		t.Fatal(err)
	}
	if r := Run(ctx, src, dst, opt, nil); r.Status != StatusSuccess {
		t.Fatalf("second run: %+v", r)
	}
	entries, err := dst.List(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		if _, ok := e.(fs.Object); ok {
			names = append(names, e.Remote())
		}
	}
	if len(names) != 1 || names[0] != "casea.txt" {
		t.Fatalf("dst files = %v, want [casea.txt]", names)
	}
}
