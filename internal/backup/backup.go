// Package backup 把一个源目录（本机路径或远端端点下的子路径）备份到一个 kopia 仓库（单目标、单次运行）。
//
// 流程参照 kopia CLI 的 snapshot create：取上一次快照作为增量基准，用仓库里的策略树
// （叠加任务的排除规则）上传，最后保存快照清单。源目录只读，绝不写入。
package backup

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kopia/kopia/fs"
	"github.com/kopia/kopia/fs/localfs"
	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/policy"
	"github.com/kopia/kopia/snapshot/upload"

	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/store"
)

// 运行结果状态。
const (
	StatusSuccess  = "success"
	StatusPartial  = "partial"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
	// StatusBlocked 表示文件数骤降防护拦下了本次快照，等待用户确认（见 RunOptions.SkipGuard）。
	StatusBlocked = "blocked"
)

const (
	// shrinkGuardMinPrev 是触发骤降防护所需的上一次完整快照最少文件数。
	shrinkGuardMinPrev = 1000
	// shrinkGuardPercent：本次文件数低于上次的这个百分比时拦截。
	shrinkGuardPercent = 10
)

const (
	// kopiaUsername 是所有快照的用户名（全局约束）。
	kopiaUsername = "starfilesync"
	// maxFailedPaths 是 Result.FailedPaths 最多保存的条数。
	maxFailedPaths = 200
	// progressInterval 是 onProgress 两次调用之间的最小间隔（最后一次调用不受限）。
	progressInterval = 250 * time.Millisecond
	// maxParallelUploads 是上传器并行读取/哈希文件数的上限。kopia 缺省取 NumCPU，
	// 每个并发写入者各持有 zstd 编码器与 pack 缓冲，多核机器上内存随核数膨胀（见 docs/perf-baseline.md）。
	maxParallelUploads = 8
)

// flushEveryFiles 是上传期间两次中途 Flush 之间新哈希的文件数。Flush 把内存中的内容索引
// （index.Builder，随写入内容数增长）写成索引 blob，限制百万文件首备的堆占用。变量供测试调小。
var flushEveryFiles int64 = 100_000

// benchParallelOverride 大于 0 时覆盖上传并行度（仅性能基线分项对比使用）。
var benchParallelOverride int

// parallelUploads 返回上传器并行度：min(NumCPU, maxParallelUploads)。
func parallelUploads() int {
	if benchParallelOverride > 0 {
		return benchParallelOverride
	}
	return min(runtime.NumCPU(), maxParallelUploads)
}

// periodicFlushHook 非 nil 时在每次中途 Flush 后调用（仅测试使用）。
var periodicFlushHook func(error)

// ErrSourceEmpty 表示源目录存在但没有任何条目。空源多半是挂载点失效，不应生成空快照。
var ErrSourceEmpty = errors.New("source is empty")

// errCanceled 用于上传器因取消而返回、但 ctx 本身没有错误的情况。
var errCanceled = errors.New("backup canceled")

// Result 是一次单目标备份的结果。
type Result struct {
	Status      string // "success" | "partial" | "failed" | "canceled" | "blocked"
	Message     string // blocked 时为拦截原因（简体中文，面向用户）
	SnapshotID  string
	Files       int64
	Bytes       int64
	ErrorCount  int64
	FailedPaths []string // 最多保存 200 条（相对源目录）
	Err         error
}

// Progress 是备份进度快照。UploadedBytes 是本次会话实际写入存储的字节数。
type Progress struct {
	HashedFiles   int64
	HashedBytes   int64
	UploadedBytes int64
	CurrentPath   string
}

// RunOptions 是单次运行的选项。
type RunOptions struct {
	// SkipGuard 为 true 时本次运行跳过文件数骤降防护（用户确认后的那一次运行）。
	SkipGuard bool
}

// SourceInfo 返回任务源目录在 kopia 中的快照来源标识。sourcePath 应为 SourceKey 的结果。
func SourceInfo(nodeName, sourcePath string) snapshot.SourceInfo {
	return snapshot.SourceInfo{Host: nodeName, UserName: kopiaUsername, Path: sourcePath}
}

// SourceKey 返回任务源在 kopia SourceInfo.Path 中的标识。
//
// 本机源（ep 为 nil）为源目录的绝对路径。远端源为 "<端点ID>:/<子路径>"：用端点 ID 而不是端点名，
// 因为端点可以改名，而快照来源必须保持稳定（否则改名后会失去增量基准与历史快照）。
// 界面需要展示时再把 ID 换成端点名。多源任务见 multiSourceKey。
func SourceKey(t store.Task, ep *endpoint.Endpoint) string {
	if len(t.SourcePaths) > 0 {
		return multiSourceKey(t)
	}
	if ep == nil {
		abs, err := filepath.Abs(t.SourcePath)
		if err != nil {
			return filepath.Clean(t.SourcePath)
		}
		return abs
	}
	return ep.ID + ":" + path.Clean("/"+t.SourcePath)
}

// TaskSourceKey 解析任务 t 的源标识（见 SourceKey）。远端源需要经 m 查到端点；查不到时返回错误，
// 不退回本机路径（否则会把策略写到、或从中清理一个毫不相干的本机来源）。
// 备份、保留清理以及按任务查询快照都应使用它，保证三者指向同一个 kopia 来源。
func TaskSourceKey(ctx context.Context, m *repomgr.Manager, t store.Task) (string, error) {
	if t.SourceEndpointID == "" {
		return SourceKey(t, nil), nil
	}
	ep, err := m.Endpoint(ctx, t.SourceEndpointID)
	if err != nil {
		return "", fmt.Errorf("backup: source endpoint: %w", err)
	}
	return SourceKey(t, &ep), nil
}

// Run 等同于 RunWith(ctx, m, t, repoID, RunOptions{}, onProgress)。
func Run(ctx context.Context, m *repomgr.Manager, t store.Task, repoID string, onProgress func(Progress)) Result {
	return RunWith(ctx, m, t, repoID, RunOptions{}, onProgress)
}

// RunWith 把任务 t 的源目录备份到仓库 repoID，返回结果（错误放在 Result.Err 中）。
// t.SourceEndpointID 非空时源为该端点下的子路径 t.SourcePath（只读访问）。
//
// onProgress 可以为 nil；非 nil 时最多每 250ms 调用一次，结束前再调用一次。调用是串行的。
//
// ctx 取消时上传器会尽快停止，Status 为 canceled，不保存快照；已上传的内容仍会刷到仓库，
// 下次运行时按内容去重复用。注意：取消依靠上传器自身的取消标志，正在进行中的单个存储操作
// 不会被打断（写会话使用不可取消的 ctx，以保证已上传内容能写入索引）。
//
// 文件数骤降防护：上一次完整快照的文件数 ≥ 1000 且本次 < 其 10% 时不保存快照，Status 为 blocked，
// Message 写明原因，Err 为 nil；已上传的内容仍会刷到仓库，确认后的运行可去重复用。
// opt.SkipGuard 跳过该防护。
func RunWith(ctx context.Context, m *repomgr.Manager, t store.Task, repoID string, opt RunOptions, onProgress func(Progress)) Result {
	root, key, missing, err := openSource(ctx, m, t)
	if err != nil {
		return failed(err)
	}
	if err := ctx.Err(); err != nil {
		return Result{Status: StatusCanceled, Err: fmt.Errorf("backup: %w", err)}
	}

	// 会话 ctx 不随调用方取消：取消只通过 Uploader.Cancel 生效，保证 Flush 能执行。
	sessCtx := context.WithoutCancel(ctx)
	rep, err := m.Open(sessCtx, repoID)
	if err != nil {
		return failed(fmt.Errorf("backup: %w", err))
	}
	defer rep.Close(sessCtx) //nolint:errcheck

	pr := newProgressAdapter(onProgress)
	si := SourceInfo(rep.ClientOptions().Hostname, key)

	var res Result
	err = repo.WriteSession(sessCtx, rep, repo.WriteSessionOptions{
		Purpose:        "starfilesync:backup",
		FlushOnFailure: true, // 失败/取消时也刷出已上传内容，供下次复用
		OnUpload:       pr.addUploaded,
	}, func(wctx context.Context, w repo.RepositoryWriter) error {
		res = snapshotSource(ctx, wctx, w, root, si, t, opt, pr)
		return res.Err
	})
	pr.emit(true)

	if err != nil && res.Err == nil {
		// 快照已保存但刷写失败：快照清单未落盘，视为失败。
		return failed(fmt.Errorf("backup: %w", err))
	}
	if err != nil && !errors.Is(err, res.Err) {
		res.Err = fmt.Errorf("%w (also: %v)", res.Err, err)
	}
	if len(missing) > 0 && (res.Status == StatusSuccess || res.Status == StatusPartial) {
		// 快照已保存，但缺了整个来源：必须让用户知道，不能算成功。
		res.Status = StatusPartial
		res.ErrorCount += int64(len(missing))
		res.FailedPaths = append(slices.Clone(missing), res.FailedPaths...)
		res.FailedPaths = res.FailedPaths[:min(len(res.FailedPaths), maxFailedPaths)]
		res.Message = fmt.Sprintf("%d 个来源不存在或无法访问，已跳过：%s", len(missing), strings.Join(missing, "、"))
	}
	return res
}

// openSource 校验并打开任务的源根目录，返回它与 SourceKey。missing 只用于多源任务：被跳过的来源。
func openSource(ctx context.Context, m *repomgr.Manager, t store.Task) (dir fs.Directory, key string, missing []string, err error) {
	if len(t.SourcePaths) > 0 {
		dir, missing, err = openMultiSource(t.SourcePaths)
		return dir, multiSourceKey(t), missing, err
	}
	dir, key, err = openSingleSource(ctx, m, t)
	return dir, key, nil, err
}

func openSingleSource(ctx context.Context, m *repomgr.Manager, t store.Task) (fs.Directory, string, error) {
	if t.SourceEndpointID == "" {
		src, err := checkSource(t.SourcePath)
		if err != nil {
			return nil, "", err
		}
		entry, err := localfs.NewEntry(src)
		if err != nil {
			return nil, "", fmt.Errorf("backup: open source: %w", err)
		}
		dir, ok := entry.(fs.Directory)
		if !ok {
			return nil, "", fmt.Errorf("backup: source %q is not a directory", src)
		}
		return dir, src, nil
	}
	ep, err := m.Endpoint(ctx, t.SourceEndpointID)
	if err != nil {
		return nil, "", fmt.Errorf("backup: source endpoint: %w", err)
	}
	dir, err := openRemoteSource(ctx, ep, t.SourcePath)
	if err != nil {
		return nil, "", err
	}
	// 与 TaskSourceKey 同一规则；这里已持有端点，直接计算以免重复查询。
	return dir, SourceKey(t, &ep), nil
}

// snapshotSource 在写会话 w 内上传 root 并保存快照。ctx 是调用方的（可取消），wctx 是会话的。
func snapshotSource(ctx, wctx context.Context, w repo.RepositoryWriter, root fs.Directory, si snapshot.SourceInfo, t store.Task, opt RunOptions, pr *progressAdapter) Result {
	// 上传前写入源目录级保留策略：kopia 长时间上传中的检查点会自行 expire（upload.go checkpointRoot），
	// 官方 CLI 的 snapshot create 也会；都必须看到任务的保留设置（未设置时为显式永久保留）。
	if err := writeTaskRetention(wctx, w, si, t.Retention); err != nil {
		return failed(fmt.Errorf("backup: %w", err))
	}
	previous, err := snapshot.FindPreviousManifests(wctx, w, si, nil)
	if err != nil {
		return failed(fmt.Errorf("backup: find previous snapshots: %w", err))
	}
	tree, err := policyTree(wctx, w, si, t.Excludes)
	if err != nil {
		return failed(err)
	}

	u := upload.NewUploader(w)
	u.Progress = pr
	u.ParallelUploads = parallelUploads()
	stop := context.AfterFunc(ctx, u.Cancel)
	defer stop()

	stopFlusher := startPeriodicFlush(wctx, w, pr.flushCh)
	man, err := u.Upload(wctx, root, tree, si, previous...)
	stopFlusher()
	if err != nil {
		if u.IsCanceled() {
			return canceled(ctx, err)
		}
		return failed(fmt.Errorf("backup: upload: %w", err))
	}
	if man.IncompleteReason != "" {
		return canceled(ctx, fmt.Errorf("snapshot incomplete: %s", man.IncompleteReason))
	}

	// blocked 时上传期间的 kopia 检查点可能已留下未完成快照清单；随后的 ApplyTaskRetention（expire）会清理它们。
	if !opt.SkipGuard {
		if msg := shrinkGuard(previous, man); msg != "" {
			files, bytes := manifestTotals(man)
			return Result{Status: StatusBlocked, Message: msg, Files: files, Bytes: bytes}
		}
	}

	id, err := snapshot.SaveSnapshot(wctx, w, man)
	if err != nil {
		return failed(fmt.Errorf("backup: save snapshot: %w", err))
	}

	res := Result{
		Status:     StatusSuccess,
		SnapshotID: string(id),
		ErrorCount: int64(man.Stats.ErrorCount) + int64(man.Stats.IgnoredErrorCount),
	}
	res.Files, res.Bytes = manifestTotals(man)
	if res.ErrorCount > 0 {
		res.Status = StatusPartial
		res.FailedPaths = pr.failedPaths()
		if len(res.FailedPaths) == 0 && man.RootEntry != nil && man.RootEntry.DirSummary != nil {
			for _, fe := range man.RootEntry.DirSummary.FailedEntries {
				res.FailedPaths = append(res.FailedPaths, fe.EntryPath)
			}
		}
	}
	return res
}

// manifestTotals 返回快照的文件数与字节数。取根目录汇总：manifest.Stats 在增量运行时不计入
// 命中缓存的文件（裁定 R10）。
func manifestTotals(man *snapshot.Manifest) (files, bytes int64) {
	if man.RootEntry != nil && man.RootEntry.DirSummary != nil {
		return man.RootEntry.DirSummary.TotalFileCount, man.RootEntry.DirSummary.TotalFileSize
	}
	return int64(man.Stats.TotalFileCount), man.Stats.TotalFileSize
}

// shrinkGuard 判断本次快照 man 相对上一次完整快照是否文件数骤降；是则返回给用户看的原因，否则返回 ""。
// previous 来自 FindPreviousManifests：若有完整快照，它排在第一个。
func shrinkGuard(previous []*snapshot.Manifest, man *snapshot.Manifest) string {
	if len(previous) == 0 || previous[0].IncompleteReason != "" {
		return ""
	}
	prevRoot := previous[0].RootEntry
	if prevRoot == nil || prevRoot.DirSummary == nil {
		return ""
	}
	prevCount := prevRoot.DirSummary.TotalFileCount
	cur, _ := manifestTotals(man)
	if prevCount < shrinkGuardMinPrev || cur*100 >= prevCount*shrinkGuardPercent {
		return ""
	}
	return fmt.Sprintf("源文件数骤降：上次 %d，本次 %d（低于 %d%%）；如确认请在 Web 上确认执行一次",
		prevCount, cur, shrinkGuardPercent)
}

// startPeriodicFlush 启动一个 goroutine：每收到一次 trigger 就 Flush 写会话。返回的函数停止它并等待退出，
// 必须在 Upload 返回后、保存快照前调用。
//
// 与上传并发 Flush 是安全的：kopia 的检查点（upload.go checkpointRoot）也在上传期间调用 repo.Flush。
// Flush 失败只记日志：已上传的内容仍在内存索引里，会话结束时的 Flush 会再试，失败则整次运行失败。
func startPeriodicFlush(ctx context.Context, w repo.RepositoryWriter, trigger <-chan struct{}) (stop func()) {
	done := make(chan struct{})
	exited := make(chan struct{})
	go func() {
		defer close(exited)
		for {
			select {
			case <-done:
				return
			case <-trigger:
				err := w.Flush(ctx)
				if err != nil {
					slog.Warn("backup: periodic flush", "err", err)
				}
				if periodicFlushHook != nil {
					periodicFlushHook(err)
				}
			}
		}
	}()
	return func() {
		close(done)
		<-exited
	}
}

// policyTree 读取仓库中适用于 si 的策略树，并把任务排除规则追加到源目录级策略的 IgnoreRules。
// 排除规则只作用于本次上传，不写回仓库。
func policyTree(ctx context.Context, rep repo.Repository, si snapshot.SourceInfo, excludes []string) (*policy.Tree, error) {
	if len(excludes) == 0 {
		tree, err := policy.TreeForSource(ctx, rep, si)
		if err != nil {
			return nil, fmt.Errorf("backup: load policy tree: %w", err)
		}
		return tree, nil
	}
	// 覆盖策略会替换源目录级已定义策略，因此以它为底再追加排除规则。
	override := &policy.Policy{}
	defined, err := policy.GetDefinedPolicy(ctx, rep, si)
	switch {
	case err == nil:
		cp := *defined
		override = &cp
	case !errors.Is(err, policy.ErrPolicyNotFound):
		return nil, fmt.Errorf("backup: load source policy: %w", err)
	}
	override.FilesPolicy.IgnoreRules = append(slices.Clone(override.FilesPolicy.IgnoreRules), excludes...)
	tree, err := policy.TreeForSourceWithOverride(ctx, rep, si, override)
	if err != nil {
		return nil, fmt.Errorf("backup: load policy tree: %w", err)
	}
	return tree, nil
}

// checkSource 校验源路径是已存在且非空的目录，返回其绝对路径。
func checkSource(p string) (string, error) {
	if p == "" {
		return "", errors.New("backup: source path is empty string")
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return "", fmt.Errorf("backup: resolve source path: %w", err)
	}
	fi, err := os.Stat(abs)
	if err != nil {
		return "", fmt.Errorf("backup: source: %w", err)
	}
	if !fi.IsDir() {
		return "", fmt.Errorf("backup: source %q is not a directory", abs)
	}
	f, err := os.Open(abs)
	if err != nil {
		return "", fmt.Errorf("backup: open source: %w", err)
	}
	defer f.Close()
	names, err := f.Readdirnames(1)
	if len(names) == 0 {
		if err != nil && !errors.Is(err, io.EOF) {
			return "", fmt.Errorf("backup: read source %q: %w", abs, err)
		}
		return "", fmt.Errorf("backup: %q: %w", abs, ErrSourceEmpty)
	}
	return abs, nil
}

func failed(err error) Result {
	return Result{Status: StatusFailed, Err: err}
}

func canceled(ctx context.Context, cause error) Result {
	base := ctx.Err()
	if base == nil {
		base = errCanceled
	}
	return Result{Status: StatusCanceled, Err: fmt.Errorf("backup: %w: %v", base, cause)}
}

// progressAdapter 把 kopia 上传器的进度事件汇总成 Progress 并节流回调；同时收集失败路径。
type progressAdapter struct {
	upload.NullUploadProgress

	onProgress func(Progress)

	hashedFiles   atomic.Int64
	hashedBytes   atomic.Int64
	uploadedBytes atomic.Int64
	currentPath   atomic.Pointer[string]

	// flushCh 在每新哈希 flushEveryFiles 个文件时收到一个信号（不阻塞，已有未处理信号时丢弃）。
	flushCh chan struct{}

	mu       sync.Mutex // 串行化 onProgress 调用，并保护以下字段
	lastEmit time.Time
	failed   []string
}

var _ upload.Progress = (*progressAdapter)(nil)

func newProgressAdapter(onProgress func(Progress)) *progressAdapter {
	return &progressAdapter{onProgress: onProgress, flushCh: make(chan struct{}, 1)}
}

// emit 调用 onProgress；force 为 false 时距上次调用不足 progressInterval 则跳过。
func (p *progressAdapter) emit(force bool) {
	if p.onProgress == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	now := time.Now()
	if !force && now.Sub(p.lastEmit) < progressInterval {
		return
	}
	p.lastEmit = now
	cur := ""
	if s := p.currentPath.Load(); s != nil {
		cur = *s
	}
	p.onProgress(Progress{
		HashedFiles:   p.hashedFiles.Load(),
		HashedBytes:   p.hashedBytes.Load(),
		UploadedBytes: p.uploadedBytes.Load(),
		CurrentPath:   cur,
	})
}

func (p *progressAdapter) addUploaded(n int64) {
	p.uploadedBytes.Add(n)
	p.emit(false)
}

func (p *progressAdapter) failedPaths() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return slices.Clone(p.failed)
}

// Enabled 返回 false：不需要上传器预先扫描整个目录估算总量。
func (p *progressAdapter) Enabled() bool { return false }

func (p *progressAdapter) HashingFile(fname string) {
	p.currentPath.Store(&fname)
	p.emit(false)
}

func (p *progressAdapter) FinishedHashingFile(_ string, _ int64) {
	if n := p.hashedFiles.Add(1); flushEveryFiles > 0 && n%flushEveryFiles == 0 {
		select {
		case p.flushCh <- struct{}{}:
		default:
		}
	}
	p.emit(false)
}

func (p *progressAdapter) HashedBytes(n int64) {
	p.hashedBytes.Add(n)
	p.emit(false)
}

func (p *progressAdapter) Error(path string, _ error, _ bool) {
	p.mu.Lock()
	if len(p.failed) < maxFailedPaths {
		p.failed = append(p.failed, path)
	}
	p.mu.Unlock()
}
