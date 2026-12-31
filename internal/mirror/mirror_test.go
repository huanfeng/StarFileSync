package mirror

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/cache"
	"github.com/rclone/rclone/fs/fserrors"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

// fixture 准备源/目标两个本地目录，并通过 endpoint.NewFs 打开。
type fixture struct {
	t       *testing.T
	srcDir  string
	dstDir  string
	src     fs.Fs
	dst     fs.Fs
	dstEp   endpoint.Endpoint
	now     time.Time
	options Options
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	base := t.TempDir()
	f := &fixture{t: t, srcDir: filepath.Join(base, "src"), dstDir: filepath.Join(base, "dst")}
	for _, d := range []string{f.srcDir, f.dstDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	f.now = time.Date(2026, 12, 8, 10, 0, 0, 0, time.Local)
	f.dstEp = endpoint.Endpoint{ID: "dst-" + filepath.Base(base), Name: "dst", Kind: endpoint.KindLocal, Path: f.dstDir}
	f.options = Options{
		DeleteMinFiles: 50,
		DeleteRatio:    0.1,
		Now:            func() time.Time { return f.now },
		NewDstFs: func(ctx context.Context, sub string) (fs.Fs, error) {
			return endpoint.NewFs(ctx, f.dstEp, sub)
		},
	}
	return f
}

func (f *fixture) open() {
	f.t.Helper()
	ctx := context.Background()
	var err error
	f.src, err = endpoint.NewFs(ctx, endpoint.Endpoint{ID: "src-" + filepath.Base(filepath.Dir(f.srcDir)), Name: "src", Kind: endpoint.KindLocal, Path: f.srcDir}, "")
	if err != nil {
		f.t.Fatal(err)
	}
	f.dst, err = endpoint.NewFs(ctx, f.dstEp, "")
	if err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) run() Result {
	f.t.Helper()
	f.open()
	return Run(context.Background(), f.src, f.dst, f.options, nil)
}

func writeFile(t *testing.T, dir, rel, content string) {
	t.Helper()
	p := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, dir, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(rel)))
	if os.IsNotExist(err) {
		return "", false
	}
	if err != nil {
		t.Fatal(err)
	}
	return string(b), true
}

// countFiles 统计 dir 下的普通文件数（不含 .starfilesync-trash）。
func countFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".starfilesync-trash" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func writeN(t *testing.T, dir string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		writeFile(t, dir, fmt.Sprintf("d/f%03d.txt", i), fmt.Sprintf("content-%d", i))
	}
}

func TestMirror_CopiesAndDeletes(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "new.txt", "new")
	writeFile(t, f.srcDir, "sub/changed.txt", "changed-v2-longer")
	writeFile(t, f.srcDir, "same.txt", "same")
	writeFile(t, f.dstDir, "sub/changed.txt", "v1")
	writeFile(t, f.dstDir, "same.txt", "same")
	writeFile(t, f.dstDir, "extra.txt", "extra")

	var progressCalls int
	f.open()
	res := Run(context.Background(), f.src, f.dst, f.options, func(Progress) { progressCalls++ })
	if res.Status != "success" {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	if got, _ := readFile(t, f.dstDir, "new.txt"); got != "new" {
		t.Errorf("new.txt=%q", got)
	}
	if got, _ := readFile(t, f.dstDir, "sub/changed.txt"); got != "changed-v2-longer" {
		t.Errorf("changed.txt=%q", got)
	}
	if _, ok := readFile(t, f.dstDir, "extra.txt"); ok {
		t.Error("extra.txt should be deleted")
	}
	if res.Deleted != 1 {
		t.Errorf("Deleted=%d want 1", res.Deleted)
	}
	if res.Transferred != 2 {
		t.Errorf("Transferred=%d want 2", res.Transferred)
	}
	if res.Bytes <= 0 {
		t.Errorf("Bytes=%d", res.Bytes)
	}
	if progressCalls == 0 {
		t.Error("onProgress never called")
	}
}

func TestMirror_EmptySourceAborts(t *testing.T) {
	f := newFixture(t)
	writeN(t, f.dstDir, 3)
	res := f.run()
	if res.Status != "failed" {
		t.Fatalf("status=%q", res.Status)
	}
	if n := countFiles(t, f.dstDir); n != 3 {
		t.Fatalf("dst files=%d want 3", n)
	}
}

func TestMirror_EmptySourceAbortsEvenWithSkipGuard(t *testing.T) {
	f := newFixture(t)
	writeN(t, f.dstDir, 3)
	f.options.SkipGuard = true
	res := f.run()
	if res.Status != "failed" {
		t.Fatalf("status=%q", res.Status)
	}
	if n := countFiles(t, f.dstDir); n != 3 {
		t.Fatalf("dst files=%d want 3", n)
	}
}

func TestMirror_SourceMissingAborts(t *testing.T) {
	f := newFixture(t)
	writeN(t, f.dstDir, 3)
	f.open()
	if err := os.RemoveAll(f.srcDir); err != nil {
		t.Fatal(err)
	}
	res := Run(context.Background(), f.src, f.dst, f.options, nil)
	if res.Status != "failed" {
		t.Fatalf("status=%q", res.Status)
	}
	if res.Err == nil {
		t.Error("expected Err")
	}
	if n := countFiles(t, f.dstDir); n != 3 {
		t.Fatalf("dst files=%d want 3", n)
	}
}

func TestMirror_DeleteGuardBlocks(t *testing.T) {
	f := newFixture(t)
	writeN(t, f.dstDir, 200)
	writeN(t, f.srcDir, 100)
	res := f.run()
	if res.Status != "blocked" {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	if res.PlannedDeletes != 100 || res.DestFiles != 200 {
		t.Errorf("PlannedDeletes=%d DestFiles=%d want 100/200", res.PlannedDeletes, res.DestFiles)
	}
	if !strings.Contains(res.Message, "100") || !strings.Contains(res.Message, "200") {
		t.Errorf("message lacks D/N: %q", res.Message)
	}
	if n := countFiles(t, f.dstDir); n != 200 {
		t.Fatalf("dst files=%d want 200", n)
	}
}

func TestMirror_DeleteGuardSmallDeletes(t *testing.T) {
	f := newFixture(t)
	writeN(t, f.dstDir, 200)
	writeN(t, f.srcDir, 170)
	res := f.run()
	if res.Status != "success" {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	if n := countFiles(t, f.dstDir); n != 170 {
		t.Fatalf("dst files=%d want 170", n)
	}
	if res.Deleted != 30 {
		t.Errorf("Deleted=%d want 30", res.Deleted)
	}
}

func TestMirror_SkipGuard(t *testing.T) {
	f := newFixture(t)
	writeN(t, f.dstDir, 200)
	writeN(t, f.srcDir, 100)
	f.options.SkipGuard, f.options.ApprovedDeletes = true, 100
	res := f.run()
	if res.Status != "success" {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	if n := countFiles(t, f.dstDir); n != 100 {
		t.Fatalf("dst files=%d want 100", n)
	}
}

func TestMirror_TrashKeepsDeleted(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays = 30
	writeFile(t, f.srcDir, "keep.txt", "keep")
	writeFile(t, f.srcDir, "mod.txt", "new-content")
	writeFile(t, f.dstDir, "keep.txt", "keep")
	writeFile(t, f.dstDir, "mod.txt", "old")
	writeFile(t, f.dstDir, "gone/old.txt", "bye")
	res := f.run()
	if res.Status != "success" {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	if _, ok := readFile(t, f.dstDir, "gone/old.txt"); ok {
		t.Error("gone/old.txt still in dst")
	}
	if got, ok := readFile(t, f.dstDir, ".starfilesync-trash/2026-12-08/gone/old.txt"); !ok || got != "bye" {
		t.Errorf("trash copy missing: ok=%v got=%q", ok, got)
	}
	if got, ok := readFile(t, f.dstDir, ".starfilesync-trash/2026-12-08/mod.txt"); !ok || got != "old" {
		t.Errorf("overwritten file not in trash: ok=%v got=%q", ok, got)
	}
}

func TestMirror_TrashWithoutFactoryFails(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays = 30
	f.options.NewDstFs = nil
	writeFile(t, f.srcDir, "a.txt", "a")
	writeFile(t, f.dstDir, "b.txt", "b")
	res := f.run()
	if res.Status != "failed" {
		t.Fatalf("status=%q", res.Status)
	}
	if _, ok := readFile(t, f.dstDir, "b.txt"); !ok {
		t.Error("b.txt deleted without trash")
	}
}

func TestMirror_TrashPurgeOld(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays = 30
	writeFile(t, f.srcDir, "a.txt", "a")
	writeFile(t, f.dstDir, ".starfilesync-trash/2026-10-01/x.txt", "old")
	writeFile(t, f.dstDir, ".starfilesync-trash/2026-11-07/y.txt", "just expired")
	writeFile(t, f.dstDir, ".starfilesync-trash/2026-11-08/z.txt", "boundary kept")
	writeFile(t, f.dstDir, ".starfilesync-trash/2026-12-01/w.txt", "recent")
	writeFile(t, f.dstDir, ".starfilesync-trash/not-a-date/v.txt", "unknown")
	res := f.run()
	if res.Status != "success" {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	for rel, want := range map[string]bool{
		".starfilesync-trash/2026-10-01/x.txt": false,
		".starfilesync-trash/2026-11-07/y.txt": false,
		".starfilesync-trash/2026-11-08/z.txt": true,
		".starfilesync-trash/2026-12-01/w.txt": true,
		".starfilesync-trash/not-a-date/v.txt": true,
	} {
		if _, ok := readFile(t, f.dstDir, rel); ok != want {
			t.Errorf("%s exists=%v want %v", rel, ok, want)
		}
	}
	if _, err := os.Stat(filepath.Join(f.dstDir, ".starfilesync-trash/2026-10-01")); !os.IsNotExist(err) {
		t.Errorf("expired dir not removed: %v", err)
	}
}

func TestMirror_TrashNotMirroredAway(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays = 30
	writeFile(t, f.srcDir, "a.txt", "a")
	writeFile(t, f.dstDir, "b.txt", "b")
	if res := f.run(); res.Status != "success" {
		t.Fatalf("first run status=%q err=%v", res.Status, res.Err)
	}
	if _, ok := readFile(t, f.dstDir, ".starfilesync-trash/2026-12-08/b.txt"); !ok {
		t.Fatal("b.txt not in trash after first run")
	}
	// 第二次运行：关闭回收站也不能删掉 .starfilesync-trash。
	f.options.TrashDays = 0
	res := f.run()
	if res.Status != "success" {
		t.Fatalf("second run status=%q err=%v", res.Status, res.Err)
	}
	if _, ok := readFile(t, f.dstDir, ".starfilesync-trash/2026-12-08/b.txt"); !ok {
		t.Fatal(".starfilesync-trash mirrored away")
	}
	if res.Deleted != 0 {
		t.Errorf("Deleted=%d want 0", res.Deleted)
	}
}

func TestMirror_Excludes(t *testing.T) {
	f := newFixture(t)
	f.options.Excludes = []string{"*.tmp", "/cache/**"}
	writeFile(t, f.srcDir, "a.txt", "a")
	writeFile(t, f.srcDir, "b.tmp", "tmp")
	writeFile(t, f.srcDir, "cache/c.txt", "c")
	writeFile(t, f.dstDir, "keep.tmp", "dst tmp")
	res := f.run()
	if res.Status != "success" {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	if _, ok := readFile(t, f.dstDir, "a.txt"); !ok {
		t.Error("a.txt not copied")
	}
	if _, ok := readFile(t, f.dstDir, "b.tmp"); ok {
		t.Error("b.tmp copied despite exclude")
	}
	if _, ok := readFile(t, f.dstDir, "cache/c.txt"); ok {
		t.Error("cache/c.txt copied despite exclude")
	}
	if _, ok := readFile(t, f.dstDir, "keep.tmp"); !ok {
		t.Error("excluded dst file deleted")
	}
}

func TestMirror_BadExcludeFails(t *testing.T) {
	f := newFixture(t)
	f.options.Excludes = []string{"{unclosed"}
	writeFile(t, f.srcDir, "a.txt", "a")
	writeFile(t, f.dstDir, "b.txt", "b")
	res := f.run()
	if res.Status != "failed" {
		t.Fatalf("status=%q", res.Status)
	}
	if _, ok := readFile(t, f.dstDir, "b.txt"); !ok {
		t.Error("b.txt deleted")
	}
}

func TestMirror_NoGlobalConfigMutation(t *testing.T) {
	if fs.GetConfig(context.Background()).DryRun {
		t.Fatal("DryRun already true before run")
	}
	f := newFixture(t)
	f.options.TrashDays = 30
	writeN(t, f.dstDir, 10)
	writeN(t, f.srcDir, 5)
	res := f.run()
	if res.Status != "success" {
		t.Fatalf("status=%q err=%v", res.Status, res.Err)
	}
	ci := fs.GetConfig(context.Background())
	if ci.DryRun {
		t.Error("global DryRun mutated")
	}
	if ci.BackupDir != "" {
		t.Errorf("global BackupDir mutated: %q", ci.BackupDir)
	}
	if ci.MaxDelete != -1 {
		t.Errorf("global MaxDelete mutated: %d", ci.MaxDelete)
	}
}

func TestMirror_CanceledContext(t *testing.T) {
	f := newFixture(t)
	writeN(t, f.srcDir, 3)
	writeN(t, f.dstDir, 5)
	f.open()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res := Run(ctx, f.src, f.dst, f.options, nil)
	if res.Status != "canceled" {
		t.Fatalf("status=%q err=%v", res.Status, res.Err)
	}
	if n := countFiles(t, f.dstDir); n != 5 {
		t.Fatalf("dst files=%d want 5", n)
	}
}

// 回收站移动应为本地后端的服务端 Move（rename），即同一个 inode，而不是复制后删除。
func TestMirror_TrashIsServerSideMove(t *testing.T) {
	f := newFixture(t)
	f.options.TrashDays = 30
	writeFile(t, f.srcDir, "keep.txt", "keep")
	writeFile(t, f.dstDir, "gone.txt", "bye")
	before, err := os.Stat(filepath.Join(f.dstDir, "gone.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if res := f.run(); res.Status != "success" {
		t.Fatalf("status=%q err=%v", res.Status, res.Err)
	}
	after, err := os.Stat(filepath.Join(f.dstDir, ".starfilesync-trash", "2026-12-08", "gone.txt"))
	if err != nil {
		t.Fatalf("trash file missing: %v", err)
	}
	if !os.SameFile(before, after) {
		t.Error("trash file is not the same inode: backup-dir used copy instead of server-side move")
	}
}

// 回收站 Fs 运行期间被 Pin 进 rclone fs 缓存，运行结束必须 Unpin，不随运行次数累积。
func TestMirror_TrashCacheNotPinnedAfterRun(t *testing.T) {
	pinnedBefore, _ := cache.EntriesWithPinCount()
	for i := 0; i < 3; i++ {
		f := newFixture(t)
		f.options.TrashDays = 30
		writeFile(t, f.srcDir, "a.txt", "a")
		writeFile(t, f.dstDir, "b.txt", "b")
		if res := f.run(); res.Status != "success" {
			t.Fatalf("status=%q err=%v", res.Status, res.Err)
		}
	}
	if pinnedAfter, _ := cache.EntriesWithPinCount(); pinnedAfter != pinnedBefore {
		t.Errorf("pinned cache entries %d -> %d", pinnedBefore, pinnedAfter)
	}
}

func TestMirror_EmptyAfterExcludesAborts(t *testing.T) {
	for _, skip := range []bool{false, true} {
		f := newFixture(t)
		writeFile(t, f.srcDir, "a.tmp", "1")
		writeFile(t, f.srcDir, "sub/b.tmp", "2")
		writeN(t, f.dstDir, 3)
		f.options.Excludes = []string{"*.tmp"}
		f.options.SkipGuard = skip
		res := f.run()
		if res.Status != StatusFailed {
			t.Fatalf("skip=%v status=%q msg=%s", skip, res.Status, res.Message)
		}
		if n := countFiles(t, f.dstDir); n != 3 {
			t.Fatalf("skip=%v dst files=%d want 3", skip, n)
		}
	}
}

// stubSync 替换 syncFn：前 failFirst 次返回 err，之后走真实 sync；返回调用计数。
func stubSync(t *testing.T, failFirst int, err error) *int {
	t.Helper()
	oldFn, oldDelay := syncFn, retryDelay
	retryDelay = 0
	calls := 0
	syncFn = func(ctx context.Context, fdst, fsrc fs.Fs, deleteEmptySrcDirs bool) error {
		calls++
		if calls <= failFirst {
			return err
		}
		return oldFn(ctx, fdst, fsrc, deleteEmptySrcDirs)
	}
	t.Cleanup(func() { syncFn, retryDelay = oldFn, oldDelay })
	return &calls
}

func TestMirror_RetriesTransientFailure(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "a.txt", "A")
	calls := stubSync(t, 2, errors.New("{Operation Failed}"))
	res := f.run()
	if res.Status != StatusSuccess {
		t.Fatalf("status=%q msg=%s", res.Status, res.Message)
	}
	if *calls != 3 {
		t.Fatalf("calls=%d want 3", *calls)
	}
	if res.Transferred != 1 {
		t.Errorf("Transferred=%d want 1（取最后一次）", res.Transferred)
	}
	if _, ok := readFile(t, f.dstDir, "a.txt"); !ok {
		t.Error("a.txt 应已镜像")
	}
}

func TestMirror_GivesUpAfterThreeAttempts(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "a.txt", "A")
	calls := stubSync(t, 100, errors.New("{Operation Failed}"))
	res := f.run()
	if res.Status != StatusFailed {
		t.Fatalf("status=%q", res.Status)
	}
	if *calls != 3 {
		t.Fatalf("calls=%d want 3", *calls)
	}
}

func TestMirror_NoRetryOnFatalError(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "a.txt", "A")
	calls := stubSync(t, 100, fserrors.FatalError(errors.New("--max-delete threshold reached")))
	res := f.run()
	if res.Status != StatusFailed || *calls != 1 {
		t.Fatalf("status=%q calls=%d", res.Status, *calls)
	}
}

func TestMirror_NoRetryWhenCanceled(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "a.txt", "A")
	f.open()
	ctx, cancel := context.WithCancel(context.Background())
	oldFn, oldDelay := syncFn, retryDelay
	retryDelay = 0
	calls := 0
	syncFn = func(context.Context, fs.Fs, fs.Fs, bool) error {
		calls++
		cancel()
		return errors.New("boom")
	}
	t.Cleanup(func() { syncFn, retryDelay = oldFn, oldDelay })
	res := Run(ctx, f.src, f.dst, f.options, nil)
	if res.Status != StatusCanceled || calls != 1 {
		t.Fatalf("status=%q calls=%d", res.Status, calls)
	}
}

// 重试不能让删除总数超过防护上限：已删的计入累计，后续尝试的 MaxDelete 相应减少。
func TestMirror_RetryMaxDeleteIsCumulative(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "keep.txt", "k")
	writeN(t, f.dstDir, 5)
	var limits []int64
	oldFn, oldDelay := syncFn, retryDelay
	retryDelay = 0
	syncFn = func(ctx context.Context, fdst, fsrc fs.Fs, d bool) error {
		limits = append(limits, fs.GetConfig(ctx).MaxDelete)
		if len(limits) == 1 {
			// 第 1 次只允许删 2 个，然后以瞬时错误失败。
			c, ci := fs.AddConfig(ctx)
			ci.MaxDelete = 2
			_ = oldFn(c, fdst, fsrc, d)
			return errors.New("{Operation Failed}")
		}
		return oldFn(ctx, fdst, fsrc, d)
	}
	t.Cleanup(func() { syncFn, retryDelay = oldFn, oldDelay })
	res := f.run()
	if res.Status != StatusSuccess {
		t.Fatalf("status=%q msg=%s", res.Status, res.Message)
	}
	if len(limits) != 2 || limits[0] != 50 || limits[1] != 48 {
		t.Fatalf("limits=%v want [50 48]", limits)
	}
	if res.Deleted != 5 {
		t.Errorf("Deleted=%d want 5（跨尝试累计）", res.Deleted)
	}
}

// 删除额度用尽后失败不再重试。
func TestMirror_NoRetryWhenDeleteBudgetExhausted(t *testing.T) {
	f := newFixture(t)
	f.options.DeleteMinFiles = 2
	writeFile(t, f.srcDir, "keep.txt", "k")
	writeN(t, f.dstDir, 2)
	oldFn, oldDelay := syncFn, retryDelay
	retryDelay = 0
	calls := 0
	syncFn = func(ctx context.Context, fdst, fsrc fs.Fs, d bool) error {
		calls++
		_ = oldFn(ctx, fdst, fsrc, d) // 删掉 2 个，用尽额度
		return errors.New("{Operation Failed}")
	}
	t.Cleanup(func() { syncFn, retryDelay = oldFn, oldDelay })
	res := f.run()
	if res.Status != StatusFailed || calls != 1 {
		t.Fatalf("status=%q calls=%d", res.Status, calls)
	}
}

func TestMirror_NoRetryOnNoRetryError(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "a.txt", "A")
	calls := stubSync(t, 100, fserrors.NoRetryError(errors.New("nope")))
	if res := f.run(); res.Status != StatusFailed || *calls != 1 {
		t.Fatalf("status=%q calls=%d", res.Status, *calls)
	}
}

// 确认后的运行有删除上限：D + max(10, D/10)；超出则失败并说明。
func TestMirror_ApprovedDeletesCapsSkipGuardRun(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "keep.txt", "k")
	writeN(t, f.dstDir, 100)
	f.options.SkipGuard = true
	f.options.ApprovedDeletes = 5 // 上限 5+10=15，实际要删 100 个
	res := f.run()
	if res.Status != StatusFailed || !strings.Contains(res.Message, "实际删除超过已确认") {
		t.Fatalf("status=%q msg=%s", res.Status, res.Message)
	}
	if n := countFiles(t, f.dstDir); n < 100-15 {
		t.Fatalf("dst files=%d, 删除超过上限 15", n)
	}
}

func TestMirror_ApprovedDeletesAllowsApprovedPlan(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "keep.txt", "k")
	writeN(t, f.dstDir, 100)
	f.options.SkipGuard = true
	f.options.ApprovedDeletes = 100
	if res := f.run(); res.Status != StatusSuccess {
		t.Fatalf("status=%q msg=%s", res.Status, res.Message)
	}
}
