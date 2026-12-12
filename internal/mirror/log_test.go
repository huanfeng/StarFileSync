package mirror

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"testing"

	"github.com/rclone/rclone/fs"
)

// recordHandler 收集所有日志记录（不过滤级别）。
type recordHandler struct {
	mu   sync.Mutex
	recs []slog.Record
}

func (h *recordHandler) Enabled(context.Context, slog.Level) bool { return true }
func (h *recordHandler) Handle(_ context.Context, r slog.Record) error {
	h.mu.Lock()
	h.recs = append(h.recs, r.Clone())
	h.mu.Unlock()
	return nil
}
func (h *recordHandler) WithAttrs([]slog.Attr) slog.Handler { return h }
func (h *recordHandler) WithGroup(string) slog.Handler      { return h }

func (h *recordHandler) records() []slog.Record {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]slog.Record(nil), h.recs...)
}

// captureRcloneLog 把 rclone 的日志输出改到 h（rclone 在包初始化时缓存了 slog.Default()，
// 之后的 slog.SetDefault 对它无效，只能用 fs.SetLogger），测试结束时恢复为默认输出。
func captureRcloneLog(t *testing.T, h slog.Handler) {
	t.Helper()
	fs.SetLogger(h)
	t.Cleanup(func() { fs.SetLogger(slog.Default().Handler()) })
}

// 预演（DryRun）不应为每个文件打一条「Skipped … as --dry-run is set」日志：20 万文件时日志达 30 MiB。
func TestPlan_DryRunIsSilent(t *testing.T) {
	f := newFixture(t)
	for i := 0; i < 120; i++ {
		writeFile(t, f.srcDir, fmt.Sprintf("s/f%03d.txt", i), "src")
		writeFile(t, f.dstDir, fmt.Sprintf("old/g%03d.txt", i), "old")
	}
	f.open()
	rec := &recordHandler{}
	captureRcloneLog(t, rec)

	fctx, err := withFilter(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	d, n, err := plan(fctx, f.src, f.dst)
	if err != nil {
		t.Fatalf("plan: %v", err)
	}
	if d != 120 || n != 120 {
		t.Fatalf("plan = (%d, %d), want (120, 120)", d, n)
	}
	var dry int
	for _, r := range rec.records() {
		if strings.Contains(r.Message, "dry-run") {
			dry++
		}
	}
	if dry != 0 {
		t.Errorf("plan logged %d dry-run records, want 0 (total records %d)", dry, len(rec.records()))
	}
}
