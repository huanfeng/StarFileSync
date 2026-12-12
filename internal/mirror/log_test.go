package mirror

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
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

// writeUnreadable 在 dir 下写 n 个不可读文件 bad/u%03d.dat，测试结束时恢复权限以便清理。
func writeUnreadable(t *testing.T, dir string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		rel := fmt.Sprintf("bad/u%03d.dat", i)
		writeFile(t, dir, rel, "secret")
		p := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.Chmod(p, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p, 0o644) })
	}
}

// 镜像失败时应记录真实的逐文件错误（数量、路径、首个错误），而不是只剩 rclone 最后一个错误。
func TestMirror_RecordsPerFileErrors(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root 可以读取 chmod 000 的文件")
	}
	f := newFixture(t)
	writeN(t, f.srcDir, 5)
	writeUnreadable(t, f.srcDir, 30)
	stubSync(t, 0, nil) // 只为把重试间隔设为 0
	rec := &recordHandler{}
	captureRcloneLog(t, newCaptureHandler(rec))

	res := f.run()
	t.Logf("message: %s", res.Message)
	if res.Status != StatusFailed {
		t.Fatalf("status=%q msg=%q", res.Status, res.Message)
	}
	// rclone 的错误数含 30 个文件，外加目标端 bad/ 目录因无文件写入而设置时间失败的 1 个。
	if res.ErrorCount < 30 || res.ErrorCount > 31 {
		t.Errorf("ErrorCount=%d want 30..31", res.ErrorCount)
	}
	files := 0
	for _, p := range res.FailedPaths {
		if strings.HasPrefix(p, "bad/u") {
			files++
		} else if p != "bad" {
			t.Errorf("failed path %q 应为相对源的路径", p)
		}
	}
	if files != 30 {
		t.Errorf("FailedPaths 含 %d 个 bad/u* 文件, want 30: %v", files, res.FailedPaths)
	}
	want := fmt.Sprintf("镜像失败：%d 个错误，例如 bad/u", res.ErrorCount)
	if !strings.HasPrefix(res.Message, want) || !strings.Contains(res.Message, "permission denied") {
		t.Errorf("message = %q, want prefix %q + permission denied", res.Message, want)
	}
	if n := countFiles(t, f.dstDir); n != 5 {
		t.Errorf("dst files=%d want 5（可读文件照常镜像）", n)
	}
	// 正式 sync 的错误日志照常输出（捕获只是旁路，不吞日志）。
	var errLogs int
	for _, r := range rec.records() {
		if r.Level >= slog.LevelError && strings.Contains(r.Message, "permission denied") {
			errLogs++
		}
	}
	if errLogs == 0 {
		t.Error("real sync errors were not logged")
	}
}

// 捕获的路径数有上限，超出部分只计数。
func TestErrorCollector_Bounded(t *testing.T) {
	c := &errorCollector{}
	for i := 0; i < maxFailedPaths+50; i++ {
		c.add(fmt.Sprintf("p%d", i), "boom")
	}
	paths, first := c.result()
	if len(paths) != maxFailedPaths {
		t.Errorf("paths=%d want %d", len(paths), maxFailedPaths)
	}
	if first != "p0: boom" {
		t.Errorf("first=%q", first)
	}
}

// 没有捕获到逐文件错误时（如未安装捕获），沿用 rclone 的最终错误并至少计 1 个错误。
func TestMirror_FailureWithoutCapturedErrors(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "a.txt", "A")
	stubSync(t, 100, errors.New("{Operation Failed}"))
	res := f.run()
	if res.Status != StatusFailed || res.ErrorCount != 1 || len(res.FailedPaths) != 0 {
		t.Fatalf("res = %+v", res)
	}
	if !strings.Contains(res.Message, "{Operation Failed}") {
		t.Errorf("message = %q", res.Message)
	}
}
