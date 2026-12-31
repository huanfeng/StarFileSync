// Package mirror 用 rclone sync 把源目录单向镜像到目标，附带源检查、删除防护与回收站。
//
// 所有 rclone 设置（DryRun、BackupDir、MaxDelete、过滤器、统计分组）都只放进 ctx，
// 不修改进程级全局配置。
package mirror

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/accounting"
	"github.com/rclone/rclone/fs/cache"
	"github.com/rclone/rclone/fs/filter"
	"github.com/rclone/rclone/fs/fserrors"
	"github.com/rclone/rclone/fs/operations"
	"github.com/rclone/rclone/fs/rc"
	rsync "github.com/rclone/rclone/fs/sync"
	"github.com/rclone/rclone/fs/walk"
)

// 运行状态取值，与 store.Run.Status 一致。
const (
	StatusSuccess  = "success"
	StatusFailed   = "failed"
	StatusCanceled = "canceled"
	StatusBlocked  = "blocked"
)

// TrashDir 是目标端回收站目录（相对目标根），镜像时始终被排除。
const TrashDir = ".starfilesync-trash"

const (
	trashDateLayout  = "2006-01-02"
	progressInterval = 500 * time.Millisecond
)

const syncAttempts = 3 // 正式 sync 的最多尝试次数（含首次）

var (
	// syncFn 与 retryDelay 是测试注入点。
	syncFn     = rsync.Sync
	retryDelay = 2 * time.Second
)

// Options 控制一次镜像。
type Options struct {
	Excludes       []string // gitignore 风格排除规则（同备份），内部翻译为 rclone 过滤规则
	DeleteMinFiles int      // 计划删除数须 > 此值才可能触发防护
	DeleteRatio    float64  // 且 > DeleteRatio × 目标现有文件数
	// ChangeRatio >0 时启用改写防护：计划替换内容的文件数 > DeleteMinFiles 且 > ChangeRatio × 目标现有文件数时拦截
	// （大量文件被加密或损坏时，删除防护看不出来）。
	ChangeRatio float64
	TrashDays   int  // >0 时启用回收站并按天数清理；0 关闭
	SkipGuard   bool // 跳过删除防护（用户确认后的单次运行）
	// ApprovedDeletes 是用户确认时被拦下的计划删除数 D。SkipGuard 时
	// 实际删除上限为 D + max(10, D/10)，超出则运行失败；因改写被拦时 D 可以是 0，同样有上限。
	ApprovedDeletes int64
	Now             func() time.Time
	// NewDstFs 在目标端点上打开 "<目标根>/<sub>" 的 Fs（与 dst 同一 rclone 配置名）。
	// TrashDays>0 时必填：rclone 的 BackupDir 需要一个与 dst 同配置的 Fs，
	// 而我们的端点是内存配置，无法由 fs.NewFs 从字符串构造。
	NewDstFs func(ctx context.Context, sub string) (fs.Fs, error)
}

// Progress 是运行中的累计进度。
type Progress struct {
	CheckedFiles, TransferredFiles, TransferredBytes, Deletes int64
}

// Result 是一次镜像的结果。
type Result struct {
	Status                    string
	Transferred, Deleted      int64
	Checks                    int64
	Bytes                     int64
	PlannedDeletes, DestFiles int64 // 防护预演得到的 D 与 N（SkipGuard 时为 0）
	PlannedChanges            int64 // 防护预演得到的将被替换内容的文件数
	// ErrorCount 是失败时最后一次 sync 尝试的错误数（rclone 统计）；失败但统计为 0 时计 1。
	ErrorCount int64
	// FailedPaths 是最后一次尝试中出错的路径（相对源/目标根，最多 maxFailedPaths 个），
	// 需要 InstallErrorCapture 才能收集。
	FailedPaths []string
	Message     string
	Err         error
}

// attemptErrors 是一次 sync 尝试的出错情况。
type attemptErrors struct {
	count int64    // rclone 统计的错误数
	paths []string // 出错路径（有上限）
	first string   // 第一个逐文件错误 "<路径>: <消息>"
}

// Run 把 src 镜像到 dst。onProgress 可为 nil。
func Run(ctx context.Context, src, dst fs.Fs, opt Options, onProgress func(Progress)) Result {
	now := time.Now
	if opt.Now != nil {
		now = opt.Now
	}
	if err := ctx.Err(); err != nil {
		return Result{Status: StatusCanceled, Message: "已取消", Err: err}
	}

	// 源检查：不可访问或为空则中止，不做任何操作。
	entries, err := src.List(ctx, "")
	if err != nil {
		return errResult(ctx, fmt.Errorf("源目录不可访问: %w", err))
	}
	if len(entries) == 0 {
		return Result{Status: StatusFailed, Message: "源目录为空，已中止镜像（未做任何删除）",
			Err: errors.New("mirror: source is empty")}
	}

	fctx, err := withFilter(ctx, opt.Excludes)
	if err != nil {
		return Result{Status: StatusFailed, Message: err.Error(), Err: err}
	}
	// 排除规则过滤后源为空同样中止：否则小目标或 SkipGuard 会把目标删光。
	if has, err := hasFiles(fctx, src); err != nil {
		return errResult(ctx, fmt.Errorf("源目录不可访问: %w", err))
	} else if !has {
		return Result{Status: StatusFailed, Message: "源目录在排除规则过滤后为空，已中止镜像（未做任何删除）",
			Err: errors.New("mirror: source is empty after excludes")}
	}

	var backupDir string
	if opt.TrashDays > 0 {
		if opt.NewDstFs == nil {
			err := errors.New("mirror: TrashDays>0 requires Options.NewDstFs")
			return Result{Status: StatusFailed, Message: "回收站已启用但无法打开回收站目录", Err: err}
		}
		sub := TrashDir + "/" + now().In(time.Local).Format(trashDateLayout)
		tfs, err := opt.NewDstFs(ctx, sub)
		if err != nil {
			return errResult(ctx, fmt.Errorf("打开回收站目录: %w", err))
		}
		// 以 Fs 自身的规范名（"starfilesync-<id>:<根>/.starfilesync-trash/<日期>"）放入 rclone 缓存，
		// sync 解析 BackupDir 时直接命中，不会走 fs.NewFs。运行期间 Pin 住防止过期，
		// 结束后 Unpin，条目按缓存过期时间自动回收。
		// 不用随机键：fs/cache 会把「非规范键 → 规范名」写进永不过期的 remap 表，
		// 每次运行泄漏一条；能清它的只有按前缀批量删除的 ClearMappingsPrefix/ClearConfig，
		// 会误伤同端点并发运行的条目。同一规范名下的 Fs 语义等价，并发运行 Put 覆盖无害，
		// Pin 计数按键累加，各自 Unpin 互不影响。
		backupDir = fs.ConfigString(tfs)
		cache.Put(backupDir, tfs)
		cache.Pin(tfs)
		defer cache.Unpin(tfs)
	}

	var res Result
	maxDelete := int64(-1)
	if opt.SkipGuard {
		maxDelete = opt.ApprovedDeletes + max(10, opt.ApprovedDeletes/10)
	}
	if !opt.SkipGuard {
		d, c, n, err := plan(fctx, src, dst)
		if err != nil {
			return errResult(ctx, fmt.Errorf("删除防护预演失败: %w", err))
		}
		res.PlannedDeletes, res.PlannedChanges, res.DestFiles = d, c, n
		limit := opt.DeleteRatio * float64(n)
		if d > int64(opt.DeleteMinFiles) && float64(d) > limit {
			res.Status = StatusBlocked
			res.Message = fmt.Sprintf("计划删除 %d 个文件，目标端现有 %d 个文件，超过防护阈值（>%d 个且 >%.0f%%），已暂停，等待确认",
				d, n, opt.DeleteMinFiles, opt.DeleteRatio*100)
			return res
		}
		if opt.ChangeRatio > 0 && c > int64(opt.DeleteMinFiles) && float64(c) > opt.ChangeRatio*float64(n) {
			res.Status = StatusBlocked
			res.Message = fmt.Sprintf("计划改写 %d 个文件，目标端现有 %d 个文件，超过防护阈值（>%d 个且 >%.0f%%），已暂停，等待确认。请先检查源文件是否正常",
				c, n, opt.DeleteMinFiles, opt.ChangeRatio*100)
			return res
		}
		// 纵深防御：预演与正式运行之间源若再缩水，rclone 会在超出允许删除数时报错。
		maxDelete = max(int64(opt.DeleteMinFiles), int64(math.Floor(limit)))
	}

	rctx, ci := fs.AddConfig(fctx)
	ci.BackupDir = backupDir
	ci.MaxDelete = maxDelete
	if backupDir != "" {
		ci.MaxDelete = -1 // 启用回收站时 rclone 的删除计数偏大，只用 deletes 限制
	}
	deletes := &deleteCap{limit: maxDelete, files: map[string]struct{}{}}
	// 目标不区分大小写（SMB、Windows/macOS 本地盘）时，源里只改了大小写的文件
	// 会被当作同一个文件而跳过，目标保留旧名；FixCase 让 rclone 把目标改成源的大小写。
	ci.FixCase = true

	// 整体重试（等价 rclone CLI 的 --retries 3）：真实 NAS 的 SMB 并发删除偶发
	// {Operation Failed}，再跑一次即成功。rclone 的 max-delete 按统计分组计数，而每次尝试
	// 用新分组，所以这里累计已删数，每次尝试的 MaxDelete = 上限 - 累计已删，三次合计
	// 不会超过防护上限；额度用尽（<=0）后失败不再重试。
	// 取消、致命错误（含 --max-delete 超限）与 NoRetry 错误不重试。
	// Result 的 Transferred/Deleted/Bytes 跨尝试累计（这些改动确实发生了），Checks 取最后一次。
	var total, p Progress
	var errs attemptErrors
	for attempt := 1; ; attempt++ {
		actx := rctx
		if maxDelete >= 0 && backupDir == "" {
			var aci *fs.ConfigInfo
			actx, aci = fs.AddConfig(rctx)
			aci.MaxDelete = max(maxDelete-total.Deletes, 0)
		}
		base := total
		cb := onProgress
		if onProgress != nil {
			cb = func(q Progress) {
				onProgress(Progress{CheckedFiles: q.CheckedFiles, TransferredFiles: base.TransferredFiles + q.TransferredFiles,
					TransferredBytes: base.TransferredBytes + q.TransferredBytes, Deletes: base.Deletes + q.Deletes})
			}
		}
		wctx, exceeded := deletes.watch(actx)
		p, errs, err = syncOnce(wctx, src, dst, cb)
		if exceeded() {
			err = errTooManyDeletes
		}
		total.TransferredFiles += p.TransferredFiles
		total.TransferredBytes += p.TransferredBytes
		total.Deletes += p.Deletes
		total.CheckedFiles = p.CheckedFiles
		if err == nil || ctx.Err() != nil || fserrors.IsFatalError(err) || fserrors.IsNoRetryError(err) ||
			attempt >= syncAttempts || (maxDelete >= 0 && backupDir == "" && total.Deletes >= maxDelete) {
			break
		}
		slog.Warn("mirror: sync failed, retrying", "attempt", attempt, "err", err)
		select {
		case <-ctx.Done():
		case <-time.After(retryDelay):
		}
		if ctx.Err() != nil {
			break
		}
	}
	res.Transferred, res.Deleted, res.Checks, res.Bytes = total.TransferredFiles, total.Deletes, total.CheckedFiles, total.TransferredBytes
	if backupDir != "" {
		res.Deleted = min(res.Deleted, deletes.count())
	}
	if err != nil {
		if opt.SkipGuard && (errors.Is(err, errTooManyDeletes) || fserrors.IsFatalError(err) && total.Deletes >= maxDelete) {
			err = fmt.Errorf("实际删除超过已确认的数量（已确认 %d 个，上限 %d 个），已中止: %w", opt.ApprovedDeletes, maxDelete, err)
		}
		r := errResult(ctx, fmt.Errorf("镜像失败：%w", err))
		if r.Status == StatusFailed {
			// 只取最后一次尝试：每次尝试都会重新比对全部文件，仍未解决的错误必然在最后一次里重现；
			// 早先尝试中出错、后来重试成功的文件不算失败。
			r.ErrorCount, r.FailedPaths = max(errs.count, 1), errs.paths
			if errs.first != "" {
				r.Message = fmt.Sprintf("镜像失败：%d 个错误，例如 %s", r.ErrorCount, errs.first)
			}
		}
		r.Transferred, r.Deleted, r.Checks, r.Bytes = res.Transferred, res.Deleted, res.Checks, res.Bytes
		r.PlannedDeletes, r.PlannedChanges, r.DestFiles = res.PlannedDeletes, res.PlannedChanges, res.DestFiles
		return r
	}

	res.Status = StatusSuccess
	res.Message = fmt.Sprintf("传输 %d 个文件，删除 %d 个文件", res.Transferred, res.Deleted)
	if opt.TrashDays > 0 {
		// 清理不带过滤器（过滤器排除了 .starfilesync-trash），统计计入本次分组但不影响已取的结果。
		group := newGroupName()
		defer deleteGroup(group)
		pctx := accounting.WithStatsGroup(ctx, group)
		if err := purgeTrash(pctx, dst, now(), opt.TrashDays); err != nil {
			res.Message += "；回收站清理失败: " + err.Error()
		}
	}
	return res
}

// syncOnce 在独立统计分组下执行一次正式 sync，返回该次尝试的最终进度与出错情况。
func syncOnce(ctx context.Context, src, dst fs.Fs, onProgress func(Progress)) (Progress, attemptErrors, error) {
	group := newGroupName()
	ctx = accounting.WithStatsGroup(ctx, group)
	defer deleteGroup(group)
	collector, unregister := registerCollector(group)
	defer unregister()
	stats := accounting.Stats(ctx)
	snapshot := func() Progress {
		return Progress{
			CheckedFiles:     stats.GetChecks(),
			TransferredFiles: stats.GetTransfers(),
			TransferredBytes: stats.GetBytes(),
			Deletes:          stats.GetDeletes(),
		}
	}
	stopProgress := startProgress(snapshot, onProgress)
	err := syncFn(ctx, dst, src, false)
	stopProgress()
	var errs attemptErrors
	if err != nil {
		errs.count = stats.GetErrors()
		errs.paths, errs.first = collector.result()
	}
	return snapshot(), errs, err
}

// plan 以 DryRun 在独立统计分组下预演一次 sync，返回计划删除数 D、计划改写数 C 与目标现有文件数 N。
// D 取 GetDeletes()（DryRun 下 DeleteFileWithBackupDir 仍计数）。
// C 是两端都存在但内容不同的文件数，由 rclone 的逐文件比对回调统计（传输数还包含新增文件，不能用）。
// N 不用 GetChecks()+D：rclone 的 checks 还计入目录（实测 200 文件/1 子目录时得 201），
// 因此改为按过滤器列举目标端对象计数。
func plan(ctx context.Context, src, dst fs.Fs) (d, c, n int64, err error) {
	pctx, ci := fs.AddConfig(ctx)
	ci.DryRun = true
	ci.BackupDir = ""
	// DryRun 下 rclone 为每个文件打一条 NOTICE「Skipped … as --dry-run is set」
	// （20 万文件约 30 MiB 日志）；预演只取计数，只保留错误日志。
	ci.LogLevel = fs.LogLevelError
	group := newGroupName()
	pctx = accounting.WithStatsGroup(pctx, group)
	defer deleteGroup(group)
	var changed atomic.Int64
	pctx = operations.WithLogger(pctx, func(_ context.Context, sigil operations.Sigil, src, _ fs.DirEntry, _ error) {
		if _, isDir := src.(fs.Directory); sigil == operations.Differ && !isDir {
			changed.Add(1)
		}
	})
	if err := rsync.Sync(pctx, dst, src, false); err != nil {
		return 0, 0, 0, err
	}
	d = accounting.Stats(pctx).GetDeletes()
	n, err = countObjects(ctx, dst)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("统计目标端文件数: %w", err)
	}
	return d, changed.Load(), n, nil
}

// hasFiles 判断 f 下（受 ctx 过滤器约束）是否至少有一个文件。
// 只算文件：只剩空目录时镜像下去同样会清空目标。不用提前终止遍历的做法，
// 因为 rclone 会把回调返回的错误记成 ERROR 日志。
func hasFiles(ctx context.Context, f fs.Fs) (bool, error) {
	n, err := countObjects(ctx, f)
	return n > 0, err
}

// countObjects 统计 f 下（受 ctx 过滤器约束）的文件数；目录不存在视为 0。
func countObjects(ctx context.Context, f fs.Fs) (int64, error) {
	var n int64
	err := walk.ListR(ctx, f, "", false, -1, walk.ListObjects, func(entries fs.DirEntries) error {
		for _, e := range entries {
			if _, ok := e.(fs.Object); ok {
				n++
			}
		}
		return nil
	})
	if errors.Is(err, fs.ErrorDirNotFound) {
		return 0, nil
	}
	return n, err
}

// withFilter 构造独立的过滤器：用户排除规则（gitignore 风格，经 gitignoreToRclone 翻译）+ 回收站目录。
func withFilter(ctx context.Context, excludes []string) (context.Context, error) {
	fi, err := filter.NewFilter(nil)
	if err != nil {
		return nil, fmt.Errorf("构造过滤器: %w", err)
	}
	for _, ex := range append(gitignoreToRclone(excludes), "/"+TrashDir+"/**") {
		if err := fi.Add(false, ex); err != nil {
			return nil, fmt.Errorf("排除规则 %q 无效: %w", ex, err)
		}
	}
	return filter.ReplaceConfig(ctx, fi), nil
}

// purgeTrash 删除回收站下日期早于 now−days 的目录；非日期命名的目录保留。
func purgeTrash(ctx context.Context, dst fs.Fs, now time.Time, days int) error {
	entries, err := dst.List(ctx, TrashDir)
	if errors.Is(err, fs.ErrorDirNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	local := now.In(time.Local)
	today := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, time.Local)
	cutoff := today.AddDate(0, 0, -days)
	var errs []error
	for _, e := range entries {
		dir, ok := e.(fs.Directory)
		if !ok {
			continue
		}
		name := strings.TrimPrefix(dir.Remote(), TrashDir+"/")
		day, err := time.ParseInLocation(trashDateLayout, name, time.Local)
		if err != nil || !day.Before(cutoff) {
			continue
		}
		if err := operations.Purge(ctx, dst, dir.Remote()); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dir.Remote(), err))
		}
	}
	return errors.Join(errs...)
}

// startProgress 每 500ms 回调一次进度；返回的 stop 会等待协程退出。
func startProgress(snapshot func() Progress, onProgress func(Progress)) (stop func()) {
	if onProgress == nil {
		return func() {}
	}
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(progressInterval)
		defer t.Stop()
		for {
			select {
			case <-done:
				return
			case <-t.C:
				onProgress(snapshot())
			}
		}
	}()
	return func() {
		close(done)
		wg.Wait()
		onProgress(snapshot())
	}
}

func errResult(ctx context.Context, err error) Result {
	if ctx.Err() != nil {
		return Result{Status: StatusCanceled, Message: "已取消", Err: err}
	}
	return Result{Status: StatusFailed, Message: err.Error(), Err: err}
}

func newGroupName() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "mirror-" + hex.EncodeToString(b)
}

// deleteGroup 移除统计分组，避免多次运行后在全局 stats 表中累积。
// rclone 未导出删除函数，经 rc 注册表调用 core/stats-delete（纯内存操作）。
func deleteGroup(group string) {
	if call := rc.Calls.Get("core/stats-delete"); call != nil {
		_, _ = call.Fn(context.Background(), rc.Params{"group": group})
	}
}
