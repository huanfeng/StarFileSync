// Package runner 负责备份与镜像任务的调度与执行：按计划或手动触发运行任务，记录每个目标的运行结果，
// 备份任务每次运行后应用保留策略，并定期对本节点维护的仓库执行 kopia 维护。
// 每个目标运行结束后发布一个 Event（见 Subscribe），供通知等模块使用。
//
// 并发规则（设计 §7）：
//   - 每个任务一个 worker goroutine，同一任务绝不并发执行；
//   - 运行中再次触发只会排队一次后续运行（容量为 1 的 trigger 通道实现合并）；
//   - 一个任务的多个目标按顺序执行，某个目标失败不影响后续目标；
//   - 每个仓库一把互斥锁，由备份与维护共享，维护绝不与写同一仓库的备份同时进行；
//   - 每个镜像目标（端点 + 子路径）一把互斥锁，键为 "endpoint:<id>:<subPath>"，不同任务不会同时写同一目标。
package runner

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/huanfeng/starfilesync/internal/backup"
	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/mirror"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/schedule"
	"github.com/huanfeng/starfilesync/internal/store"
	"github.com/huanfeng/starfilesync/internal/watch"
)

const (
	// maintenanceInterval 是同一仓库两次维护之间的间隔。
	maintenanceInterval = 24 * time.Hour
	// maintenanceFirstDelay 是启动后第一次维护的延迟，避免与启动时的计划备份争抢。
	// kopia ModeAuto 会自行判断维护是否到期，因此启动后尽早调用一次是安全的。
	maintenanceFirstDelay = time.Minute
	// maxSleep 是调度循环两次醒来之间的最长间隔，用来容忍系统休眠、时钟跳变等情况。
	maxSleep = time.Minute
	// watchDebounce 是文件变化监听的去抖时间。
	watchDebounce = 30 * time.Second
	// eventBuffer 是事件队列容量；满时丢弃最旧的事件。
	eventBuffer = 256
	// runsKeepPerTask 是每个任务保留的运行记录条数：频繁运行的任务（如监听活跃目录，
	// 最快每 30 秒一次）否则会让 runs 表无限增长。
	runsKeepPerTask = 1000
	// verifyInterval 是同一仓库两次完整性校验之间的间隔。
	verifyInterval = 7 * 24 * time.Hour
)

// 监听相关的可替换变量（测试中缩短）。
var (
	watchDebounceDur = watchDebounce
	// degradedInterval 是监听退化后定期触发的间隔。
	degradedInterval = 10 * time.Minute
	// newWatcher 是 watch.New 的注入点（测试用）。
	newWatcher = watch.New
	// runsKeep 是 runsKeepPerTask 的注入点（测试用）。
	runsKeep = runsKeepPerTask
)

// 运行记录的目标类型（store.Run.TargetKind / Event.TargetKind）。
const (
	TargetRepo     = "repo"
	TargetEndpoint = "endpoint"
)

// execFunc 执行一次单目标备份，签名同 backup.RunWith（去掉 Manager）。
type execFunc func(ctx context.Context, t store.Task, repoID string, opt backup.RunOptions, onProgress func(backup.Progress)) backup.Result

// mirrorExecFunc 执行一次单目标镜像。skipGuard 为 true 时跳过删除防护，
// 此时 approvedDeletes 是用户确认的计划删除数（实际删除上限在其基础上留少量余量）。
type mirrorExecFunc func(ctx context.Context, t store.Task, target store.MirrorTarget, skipGuard bool, approvedDeletes int64, onProgress func(mirror.Progress)) mirror.Result

// ErrNothingToConfirm 表示任务当前没有被拦下的运行，无需确认。
var ErrNothingToConfirm = errors.New("runner: nothing to confirm")

// Event 是一个目标运行结束的事件。
type Event struct {
	Task       store.Task
	TargetKind string // TargetRepo | TargetEndpoint
	TargetID   string // 仓库 ID 或端点 ID
	TargetName string // 仓库名；镜像目标为 "<端点名>/<子路径>"
	Run        store.Run
	// PrevStatus 是该任务在这个目标上的上一次运行状态（没有则为空），用于判断是否恢复。
	// 内存中按 端点+子路径 区分镜像目标；进程启动后的第一次只能从运行记录按 端点 ID 查找。
	PrevStatus string
	// Verify 为 true 表示这是备份库完整性校验的结果而不是任务运行：Task 只有 Name（备份库名），
	// TargetKind 为 TargetRepo。
	Verify bool
}

// TaskStatus 是任务的运行时状态，供 API 和托盘使用。
type TaskStatus struct {
	TaskID   string
	Running  bool
	Pending  bool // 运行中又被触发，结束后会再运行一次
	NextRun  *time.Time
	Progress *backup.Progress // 仅备份运行中非 nil
	// MirrorProgress 仅镜像运行中非 nil。
	MirrorProgress *mirror.Progress
	LastStatus     string // 最近一次运行的汇总状态；没有运行过为空
	LastFinished   *time.Time
	// Blocked 表示最近一次运行中有目标被防护拦下（blocked），等待用户确认（Confirm）。
	Blocked        bool
	BlockedMessage string // 拦截原因；多个目标被拦时用 "; " 连接
	// WatchDegraded 表示文件监听已退化为定期扫描（见 SetWatchDegraded）。
	WatchDegraded bool
	// LastMessage 是最近一次已完成运行中任一目标的非空消息（失败/部分/阻止原因）；没有则为空。
	LastMessage string
}

// Runner 调度并执行备份任务。
type Runner struct {
	st  *store.Store
	now func() time.Time

	// 以下函数默认绑定到 Manager，测试中可替换。
	exec       execFunc
	mirrorExec mirrorExecFunc
	retain     func(ctx context.Context, t store.Task, repoID string) (int, error)
	maintain   func(ctx context.Context, repoID string) error
	verify     func(ctx context.Context, repoID string) (backup.VerifyResult, error)

	// events 是事件队列（容量 eventBuffer），由 Start 启动的单个 goroutine 分发给订阅者。
	events chan Event

	reload chan struct{} // 容量 1：唤醒调度循环
	// paused 为 true 时定时与文件监听触发都不发起新运行（手动 Trigger 不受影响）。
	paused atomic.Bool
	wg     sync.WaitGroup

	mu           sync.Mutex
	ctx          context.Context // Start 传入的 ctx；nil 表示尚未启动
	stopped      bool            // 调度循环已退出，不再启动新的 goroutine
	tasks        map[string]*taskState
	order        []string // Status 的输出顺序（与 store.ListTasks 一致）
	repoLocks    map[string]targetLock
	maintNext    map[string]time.Time
	maintRunning map[string]bool
	subscribers  []func(Event)
	watchers     map[string]*watchEntry
}

// watchEntry 是一个任务正在运行的文件监听。
type watchEntry struct {
	path, excludes string
	ctx            context.Context
	cancel         context.CancelFunc
}

// taskState 是单个任务的运行时状态，除 trigger 外的字段都由 Runner.mu 保护。
type taskState struct {
	trigger chan struct{} // 容量 1：触发合并
	cancel  context.CancelFunc
	started bool // worker 已启动
	// runCancel 取消当前这一次运行（不影响 worker）；没有运行时为 nil。见 CancelRun。
	runCancel context.CancelFunc

	enabled bool
	spec    schedule.Spec
	next    *time.Time

	running        bool
	progress       *backup.Progress
	mirrorProgress *mirror.Progress
	lastStatus     string
	lastFinished   *time.Time
	lastMessage    string

	// confirm 是 Confirm 为被拦目标登记的一次性批准（lockKey -> 批准的计划删除数；
	// 备份目标为 0），下一次 runTask 开始时整体消费。只对当时被拦的目标生效。
	confirm map[string]int64
	// confirmUnknown 为 true 表示 Confirm 时不知道具体是哪些目标被拦（进程重启后 blocked 状态
	// 来自历史记录）：备份目标仍可跳过防护（不涉及删除），镜像目标不跳过，
	// 会重新被拦并记录计划删除数，需要再确认一次——「确认」绝不能给镜像无上限的删除额度。
	confirmUnknown bool
	// blockedTargets 记录当前被拦的目标：lockKey -> 镜像的计划删除数 D（备份为 0）。
	// 只保存在内存，重启后丢失，此时见 confirmUnknown。
	blockedTargets map[string]int64
	blockedUnknown bool // blocked 状态来自历史记录，不知道具体目标
	blocked        bool
	blockedMsg     string
	watchDegraded  bool
	// prev 是各目标（键同目标锁）的上一次运行状态。
	prev map[string]string
}

// New 创建 Runner。now 为 nil 时使用 time.Now；now 只用于调度计算。
func New(st *store.Store, m *repomgr.Manager, now func() time.Time) *Runner {
	if now == nil {
		now = time.Now
	}
	r := &Runner{
		st:           st,
		now:          now,
		reload:       make(chan struct{}, 1),
		events:       make(chan Event, eventBuffer),
		tasks:        map[string]*taskState{},
		repoLocks:    map[string]targetLock{},
		maintNext:    map[string]time.Time{},
		maintRunning: map[string]bool{},
		watchers:     map[string]*watchEntry{},
	}
	r.UseOps(LocalOps(m, now))
	return r
}

// Ops 是 Runner 依赖的重活：默认在本进程执行（LocalOps），正式运行时由 worker 包放到子进程。
type Ops struct {
	Backup   func(ctx context.Context, t store.Task, repoID string, opt backup.RunOptions, onProgress func(backup.Progress)) backup.Result
	Mirror   func(ctx context.Context, t store.Task, target store.MirrorTarget, skipGuard bool, approvedDeletes int64, onProgress func(mirror.Progress)) mirror.Result
	Retain   func(ctx context.Context, t store.Task, repoID string) (int, error)
	Maintain func(ctx context.Context, repoID string) error
	Verify   func(ctx context.Context, repoID string) (backup.VerifyResult, error)
}

// UseOps 替换执行方式。须在 Start 之前调用。
func (r *Runner) UseOps(o Ops) {
	r.exec, r.mirrorExec, r.retain, r.maintain, r.verify = o.Backup, o.Mirror, o.Retain, o.Maintain, o.Verify
}

// LocalOps 返回在本进程内执行的实现。now 为 nil 时使用 time.Now。
func LocalOps(m *repomgr.Manager, now func() time.Time) Ops {
	if now == nil {
		now = time.Now
	}
	return Ops{
		Backup: func(ctx context.Context, t store.Task, repoID string, opt backup.RunOptions, p func(backup.Progress)) backup.Result {
			return backup.RunWith(ctx, m, t, repoID, opt, p)
		},
		Mirror: func(ctx context.Context, t store.Task, mt store.MirrorTarget, skip bool, approved int64, p func(mirror.Progress)) mirror.Result {
			return runMirror(ctx, m, now, t, mt, skip, approved, p)
		},
		Retain: func(ctx context.Context, t store.Task, repoID string) (int, error) {
			return backup.ApplyTaskRetention(ctx, m, t, repoID)
		},
		Maintain: func(ctx context.Context, repoID string) error {
			return backup.Maintain(ctx, m, repoID)
		},
		Verify: func(ctx context.Context, repoID string) (backup.VerifyResult, error) {
			return backup.Verify(ctx, m, repoID, backup.VerifyReadPercent)
		},
	}
}

// Start 把残留的 running 记录标记为失败，加载任务并启动调度循环。只能调用一次。
// ctx 取消后，正在运行的备份被取消，所有 goroutine 退出；用 Wait 等待它们结束。
func (r *Runner) Start(ctx context.Context) {
	if err := r.st.MarkStaleRunsFailed(ctx); err != nil {
		slog.Error("runner: mark stale runs failed", "err", err)
	}
	r.mu.Lock()
	r.ctx = ctx
	for id, ts := range r.tasks { // Start 之前 Trigger 过的任务
		r.startWorkerLocked(id, ts)
	}
	r.mu.Unlock()

	r.refresh(ctx)
	r.wg.Add(2)
	go r.loop(ctx)
	go r.dispatch(ctx)
}

// runMirror 是 mirrorExec 的默认实现：解析源与目标端点后执行镜像。
// 本机源用一个临时的本地端点表示（ID 为 "local-src-<任务ID>"）。
func runMirror(ctx context.Context, m *repomgr.Manager, now func() time.Time, t store.Task, mt store.MirrorTarget,
	skip bool, approved int64, p func(mirror.Progress)) mirror.Result {
	fail := func(err error) mirror.Result {
		if ctx.Err() != nil {
			return mirror.Result{Status: mirror.StatusCanceled, Message: "已取消", Err: err}
		}
		return mirror.Result{Status: mirror.StatusFailed, Message: err.Error(), Err: err}
	}
	src := endpoint.Endpoint{ID: "local-src-" + t.ID, Name: t.SourcePath, Kind: endpoint.KindLocal, Path: t.SourcePath}
	srcSub := ""
	if t.SourceEndpointID != "" {
		ep, err := m.Endpoint(ctx, t.SourceEndpointID)
		if err != nil {
			return fail(err)
		}
		src, srcSub = ep, t.SourcePath
	}
	dst, err := m.Endpoint(ctx, mt.EndpointID)
	if err != nil {
		return fail(err)
	}
	o := t.Mirror.WithDefaults()
	return mirror.RunEndpoints(ctx, src, srcSub, dst, mt.SubPath, mirror.Options{
		Excludes:        t.Excludes,
		DeleteMinFiles:  o.DeleteMinFiles,
		DeleteRatio:     o.DeleteRatio,
		ChangeRatio:     o.ChangeRatio,
		TrashDays:       o.TrashDays,
		SkipGuard:       skip,
		ApprovedDeletes: approved,
		Now:             now,
	}, p)
}

// Subscribe 注册事件回调。回调在 Runner 的事件分发 goroutine 中串行执行，不阻塞任务运行；
// 回调较慢时事件在队列中积压，队列满（eventBuffer）时丢弃最旧的事件。
// 注意 Wait 会等待正在执行的回调返回。
func (r *Runner) Subscribe(fn func(Event)) {
	r.mu.Lock()
	r.subscribers = append(r.subscribers, fn)
	r.mu.Unlock()
}

// publish 把事件放入队列，永不阻塞：队列满时丢弃最旧的事件。
func (r *Runner) publish(ev Event) {
	for {
		select {
		case r.events <- ev:
			return
		default:
		}
		select {
		case old := <-r.events:
			slog.Warn("runner: event queue full, dropped oldest event",
				"task", old.Task.ID, "target", old.TargetID, "status", old.Run.Status)
		default:
		}
	}
}

// dispatch 把队列中的事件依次交给所有订阅者，直到 ctx 取消（剩余事件丢弃）。
func (r *Runner) dispatch(ctx context.Context) {
	defer r.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-r.events:
			r.mu.Lock()
			subs := r.subscribers
			r.mu.Unlock()
			for _, fn := range subs {
				deliver(fn, ev)
			}
		}
	}
}

// deliver 调用一个订阅者；订阅者 panic 只记日志，不影响其他订阅者和分发 goroutine。
func deliver(fn func(Event), ev Event) {
	defer func() {
		if p := recover(); p != nil {
			slog.Error("runner: event subscriber panicked", "task", ev.Task.ID, "panic", p)
		}
	}()
	fn(ev)
}

// Confirm 确认被防护拦下的运行并触发一次运行。批准绑定到当时被拦的目标：
// 只有这些目标在下一次运行中跳过防护（镜像目标的删除上限为被拦时的计划删除数加余量），
// 其它目标照常走防护。任务当前没有被拦的运行时返回 ErrNothingToConfirm。
func (r *Runner) Confirm(taskID string) error {
	r.mu.Lock()
	ts := r.stateLocked(taskID)
	if !ts.blocked {
		r.mu.Unlock()
		return ErrNothingToConfirm
	}
	ts.confirm = map[string]int64{}
	for k, d := range ts.blockedTargets {
		ts.confirm[k] = d
	}
	ts.confirmUnknown = ts.blockedUnknown
	r.mu.Unlock()
	r.Trigger(taskID)
	return nil
}

// ClearBlocked 清除任务的被拦状态、拦截原因和待消费的确认。任务被修改或删除时调用：
// 旧的拦截（和旧的计划删除数）对新配置不再有意义。
func (r *Runner) ClearBlocked(taskID string) {
	r.mu.Lock()
	if ts := r.tasks[taskID]; ts != nil {
		ts.blocked, ts.blockedMsg, ts.blockedUnknown = false, "", false
		ts.blockedTargets, ts.confirm, ts.confirmUnknown = nil, nil, false
	}
	r.mu.Unlock()
}

// SetWatchDegraded 设置任务的监听退化标记（由文件监听模块调用）。
func (r *Runner) SetWatchDegraded(taskID string, degraded bool) {
	r.mu.Lock()
	r.stateLocked(taskID).watchDegraded = degraded
	r.mu.Unlock()
}

// Wait 阻塞直到 Start 启动的所有 goroutine 退出（需先取消 Start 的 ctx）。
func (r *Runner) Wait() { r.wg.Wait() }

// SetPaused 设置全局暂停：暂停期间定时、文件监听及监听退化后的定期扫描都不发起新运行，
// 正在运行的不打断，手动 Trigger 不受影响。
func (r *Runner) SetPaused(p bool) { r.paused.Store(p) }

// Paused 返回当前是否全局暂停。
func (r *Runner) Paused() bool { return r.paused.Load() }

// autoTrigger 是自动触发（监听、退化扫描）的入口：暂停时丢弃。
func (r *Runner) autoTrigger(taskID string) {
	if r.paused.Load() {
		return
	}
	r.Trigger(taskID)
}

// Trigger 请求立即运行任务（手动运行，不检查 Enabled）。任务正在运行时，多次触发合并为一次后续运行。
func (r *Runner) Trigger(taskID string) {
	r.mu.Lock()
	ts := r.stateLocked(taskID)
	r.mu.Unlock()
	select {
	case ts.trigger <- struct{}{}:
	default: // 已有待运行的触发，合并
	}
}

// Reload 在任务增删改之后调用，让调度循环重新加载任务并计算下次运行时间。
func (r *Runner) Reload() {
	select {
	case r.reload <- struct{}{}:
	default:
	}
}

// Status 返回所有任务的运行时状态（顺序同 store.ListTasks）。
func (r *Runner) Status() []TaskStatus {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]TaskStatus, 0, len(r.order))
	for _, id := range r.order {
		ts := r.tasks[id]
		if ts == nil {
			continue
		}
		s := TaskStatus{
			TaskID:      id,
			Running:     ts.running,
			Pending:     len(ts.trigger) > 0,
			LastStatus:  ts.lastStatus,
			LastMessage: ts.lastMessage,

			Blocked:        ts.blocked,
			BlockedMessage: ts.blockedMsg,
			WatchDegraded:  ts.watchDegraded,
		}
		if ts.next != nil {
			n := *ts.next
			s.NextRun = &n
		}
		if ts.progress != nil {
			p := *ts.progress
			s.Progress = &p
		}
		if ts.mirrorProgress != nil {
			p := *ts.mirrorProgress
			s.MirrorProgress = &p
		}
		if ts.lastFinished != nil {
			f := *ts.lastFinished
			s.LastFinished = &f
		}
		out = append(out, s)
	}
	return out
}

// loop 是调度循环：每次醒来重新加载任务、触发到期任务、安排到期维护，然后睡到最早的下次运行。
func (r *Runner) loop(ctx context.Context) {
	defer r.wg.Done()
	timer := time.NewTimer(0)
	defer timer.Stop()
	first := true
	for {
		if !first {
			r.refresh(ctx)
		}
		first = false
		wait := r.fireDue()
		r.maintainDue(ctx)
		timer.Reset(wait)
		select {
		case <-ctx.Done():
			r.mu.Lock()
			r.stopped = true
			r.mu.Unlock()
			return
		case <-r.reload:
		case <-timer.C:
		}
	}
}

// refresh 从 store 重新加载任务：新增任务建立状态，删除的任务（不在运行时）停止其 worker，
// 调度规格或启用状态变化时重新计算下次运行时间。
func (r *Runner) refresh(ctx context.Context) {
	tasks, err := r.st.ListTasks(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("runner: list tasks", "err", err)
		}
		return
	}
	now := r.now()

	r.mu.Lock()
	defer r.mu.Unlock()
	seen := make(map[string]bool, len(tasks))
	r.order = r.order[:0]
	for _, t := range tasks {
		seen[t.ID] = true
		r.order = append(r.order, t.ID)
		_, existed := r.tasks[t.ID]
		ts := r.stateLocked(t.ID)
		if !existed {
			r.loadLastRunLocked(ctx, t.ID, ts)
		}
		changed := !existed || ts.enabled != t.Enabled || ts.spec != t.Schedule
		ts.enabled, ts.spec = t.Enabled, t.Schedule
		if !t.Enabled {
			ts.next = nil
		} else if changed || ts.next == nil {
			ts.next = initialNextRun(t.Schedule, now, ts.lastFinished)
		}
	}
	for id, ts := range r.tasks {
		if !seen[id] && !ts.running {
			if ts.cancel != nil {
				ts.cancel()
			}
			delete(r.tasks, id)
		}
	}
	r.syncWatchersLocked(tasks)
}

// syncWatchersLocked 让文件监听与任务配置一致：为 Watch 且本机源且启用的任务启动监听，
// 不再符合条件或 SourcePath/Excludes 变化的任务停止（变化时重建，同时清除退化标记）。
func (r *Runner) syncWatchersLocked(tasks []store.Task) {
	want := map[string]store.Task{}
	for _, t := range tasks {
		if t.Watch && t.SourceEndpointID == "" && t.Enabled {
			want[t.ID] = t
		}
	}
	for id, e := range r.watchers {
		t, ok := want[id]
		if ok && e.path == t.SourcePath && e.excludes == strings.Join(t.Excludes, "\n") {
			continue
		}
		e.cancel()
		delete(r.watchers, id)
		if ts := r.tasks[id]; ts != nil {
			ts.watchDegraded = false
		}
	}
	if r.ctx == nil || r.stopped || r.ctx.Err() != nil {
		return
	}
	for id, t := range want {
		if _, ok := r.watchers[id]; ok {
			continue
		}
		r.startWatchLocked(id, t)
	}
}

// startWatchLocked 启动一个任务的监听。监听的回调只在后台 goroutine 中执行，因此持锁调用 watch.New 是安全的。
func (r *Runner) startWatchLocked(id string, t store.Task) {
	ctx, cancel := context.WithCancel(r.ctx)
	e := &watchEntry{path: t.SourcePath, excludes: strings.Join(t.Excludes, "\n"), ctx: ctx, cancel: cancel}
	w, err := newWatcher(t.SourcePath, t.Excludes, watchDebounceDur,
		func() { r.autoTrigger(id) },
		func(degraded bool) { r.watchDegraded(id, e, degraded) })
	r.watchers[id] = e
	if err != nil {
		// 启动失败（如 inotify 上限）与运行中退化同样处理：标记 watchDegraded 并改为定期扫描。
		// 条目保留在 watchers 中，配置不变时 Reload 不会反复重试；配置变化时 cancel 会停掉扫描。
		slog.Warn("runner: start watch failed, falling back to periodic scan", "task", id, "path", t.SourcePath, "err", err)
		r.stateLocked(id).watchDegraded = true
		r.wg.Add(1)
		go r.pollDegraded(ctx, id)
		return
	}
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		<-ctx.Done()
		w.Close()
	}()
}

// watchDegraded 处理监听上报的退化：标记任务状态并启动定期触发。过期的监听（已被替换）的上报被忽略。
func (r *Runner) watchDegraded(id string, e *watchEntry, degraded bool) {
	r.mu.Lock()
	cur := r.watchers[id] == e
	if cur {
		r.stateLocked(id).watchDegraded = degraded
	}
	r.mu.Unlock()
	if cur && degraded {
		r.wg.Add(1) // 调用方是监听 goroutine，其退出被 Wait 等待，因此 Wait 不会已返回
		go r.pollDegraded(e.ctx, id)
	}
}

// pollDegraded 在监听退化后立即触发一次（可能已漏掉事件），之后每 degradedInterval 触发一次。
func (r *Runner) pollDegraded(ctx context.Context, id string) {
	defer r.wg.Done()
	r.autoTrigger(id)
	tk := time.NewTicker(degradedInterval)
	defer tk.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tk.C:
			r.autoTrigger(id)
		}
	}
}

// loadLastRunLocked 用最近一条运行记录初始化任务的 LastStatus/LastFinished/Blocked。
func (r *Runner) loadLastRunLocked(ctx context.Context, id string, ts *taskState) {
	runs, err := r.st.ListRuns(ctx, id, 1, 0)
	if err != nil {
		slog.Warn("runner: load last run", "task", id, "err", err)
		return
	}
	if len(runs) == 0 || runs[0].Status == "running" {
		return
	}
	ts.lastStatus = runs[0].Status
	ts.lastFinished = runs[0].FinishedAt
	ts.lastMessage = runs[0].Message
	if runs[0].Status == backup.StatusBlocked {
		ts.blocked, ts.blockedMsg, ts.blockedUnknown = true, runs[0].Message, true
	}
}

// initialNextRun 计算任务加载或调度变更时的下次运行时间。
//
// 间隔调度以上次运行结束时间为基准（逾期则立即运行），否则频繁重启的进程（桌面端）会不断把计时清零，
// 任务永远不运行。按时刻的调度（daily/weekly/cron）从 now 起算，错过的时刻不补跑。
func initialNextRun(spec schedule.Spec, now time.Time, lastFinished *time.Time) *time.Time {
	fromNow := nextRun(spec, now)
	if spec.Kind == schedule.KindInterval && lastFinished != nil && fromNow != nil {
		// 取较早者：上次结束时间若因时钟回拨落在未来，也不会推迟超过一个间隔。
		if n, ok := spec.Next(*lastFinished); ok && n.Before(*fromNow) {
			return &n
		}
	}
	return fromNow
}

func nextRun(spec schedule.Spec, now time.Time) *time.Time {
	n, ok := spec.Next(now)
	if !ok {
		return nil
	}
	return &n
}

// fireDue 触发所有到期任务并计算其下次运行时间，返回距最早下次运行的等待时长（不超过 maxSleep）。
// 错过的多次运行不会补跑，只触发一次。
func (r *Runner) fireDue() time.Duration {
	now := r.now()
	wait := maxSleep
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ts := range r.tasks {
		if ts.next == nil {
			continue
		}
		if !now.Before(*ts.next) {
			if !r.paused.Load() {
				select {
				case ts.trigger <- struct{}{}:
				default:
				}
			}
			ts.next = nextRun(ts.spec, now)
			if ts.next == nil {
				continue
			}
		}
		wait = min(wait, ts.next.Sub(now))
	}
	return max(wait, 0)
}

// stateLocked 返回任务状态，不存在时创建（已启动时同时启动 worker）。
func (r *Runner) stateLocked(id string) *taskState {
	ts, ok := r.tasks[id]
	if !ok {
		ts = &taskState{trigger: make(chan struct{}, 1)}
		r.tasks[id] = ts
	}
	if r.ctx != nil {
		r.startWorkerLocked(id, ts)
	}
	return ts
}

func (r *Runner) startWorkerLocked(id string, ts *taskState) {
	if ts.started || r.stopped || r.ctx.Err() != nil {
		return
	}
	ctx, cancel := context.WithCancel(r.ctx)
	ts.started, ts.cancel = true, cancel
	r.wg.Add(1)
	go r.worker(ctx, id, ts)
}

// worker 串行执行一个任务的所有触发。
func (r *Runner) worker(ctx context.Context, id string, ts *taskState) {
	defer r.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ts.trigger:
		}
		if ctx.Err() != nil {
			return
		}
		runCtx, cancel := context.WithCancel(ctx)
		r.mu.Lock()
		ts.runCancel = cancel
		r.mu.Unlock()
		r.runTask(runCtx, id, ts)
		r.mu.Lock()
		ts.runCancel = nil
		r.mu.Unlock()
		cancel()
	}
}

// CancelRun 取消任务当前的这一次运行（worker 保留，之后的触发照常运行），同时丢弃运行中合并的
// 待运行触发，免得取消后立即又开始一次。被打断的目标记为 canceled，剩余目标不再开始。
// 任务当前没有运行时返回 false。
func (r *Runner) CancelRun(taskID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	ts := r.tasks[taskID]
	// 只看 running：worker 已取走触发但还没开始（或已结束）的窗口里不算运行中，
	// 否则会返回成功却只丢掉了排队的触发。
	if ts == nil || !ts.running || ts.runCancel == nil {
		return false
	}
	select {
	case <-ts.trigger:
	default:
	}
	// 运行中 Confirm 登记的批准只属于被丢弃的那次触发（本次运行开始时已消费过），一并作废，
	// 否则之后某次普通运行会跳过防护。
	ts.confirm, ts.confirmUnknown = nil, false
	ts.runCancel()
	return true
}

// target 是一次运行中的单个目标。
type target struct {
	kind    string // TargetRepo | TargetEndpoint
	id      string // 仓库 ID 或端点 ID（写入 Run.RepoID）
	lockKey string // 目标锁的键，同时用作 taskState.prev 的键
	mirror  store.MirrorTarget
}

// targetsOf 按任务模式列出目标。
func targetsOf(t store.Task) []target {
	var out []target
	if t.Mode == store.ModeMirror {
		for _, mt := range t.MirrorTargets {
			out = append(out, target{kind: TargetEndpoint, id: mt.EndpointID,
				lockKey: "endpoint:" + mt.EndpointID + ":" + mt.SubPath, mirror: mt})
		}
		return out
	}
	for _, id := range t.TargetRepoIDs {
		out = append(out, target{kind: TargetRepo, id: id, lockKey: id})
	}
	return out
}

// runTask 按顺序对任务的每个目标执行一次备份或镜像。任务配置在每次运行时从 store 重新读取。
// Confirm 登记的批准在这里整体消费，只作用于登记时被拦的目标。
func (r *Runner) runTask(ctx context.Context, id string, ts *taskState) {
	r.mu.Lock()
	approvals, approveUnknown := ts.confirm, ts.confirmUnknown
	ts.confirm, ts.confirmUnknown = nil, false
	r.mu.Unlock()

	t, err := r.st.GetTask(ctx, id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			slog.Error("runner: load task", "task", id, "err", err)
		}
		return
	}
	targets := targetsOf(t)
	if len(targets) == 0 {
		return
	}

	r.mu.Lock()
	ts.running, ts.progress, ts.mirrorProgress = true, nil, nil
	r.mu.Unlock()

	var statuses, blockedMsgs []string
	var lastMsg, failMsg string // lastMsg：首个非空消息；failMsg：首个非成功目标的消息（优先）
	for _, tg := range targets {
		if ctx.Err() != nil {
			break // 正在关闭：剩余目标不再开始
		}
		approved, skip := approvals[tg.lockKey]
		if !skip && approveUnknown && tg.kind != TargetEndpoint {
			skip = true // 备份的骤降防护不涉及删除，重启后无法区分目标时放行
		}
		run := r.runTarget(ctx, t, tg, skip, approved, ts)
		statuses = append(statuses, run.Status)
		if lastMsg == "" {
			lastMsg = run.Message
		}
		if failMsg == "" && run.Status != backup.StatusSuccess {
			failMsg = run.Message
		}
		if run.Status == backup.StatusBlocked {
			blockedMsgs = append(blockedMsgs, run.Message)
		}
	}

	fin := r.now()
	r.mu.Lock()
	ts.running, ts.progress, ts.mirrorProgress = false, nil, nil
	if failMsg != "" {
		lastMsg = failMsg
	}
	if len(statuses) > 0 {
		ts.lastStatus, ts.lastFinished, ts.lastMessage = aggregate(statuses), &fin, lastMsg
		ts.blocked, ts.blockedMsg = len(blockedMsgs) > 0, strings.Join(blockedMsgs, "; ")
		ts.blockedUnknown = false // 本次运行已重新得到被拦目标的精确记录
	}
	r.mu.Unlock()
}

// runTarget 在持有目标锁的情况下对单个目标执行一次运行，记录一条 Run 并发布事件，返回该 Run。
// 等锁期间 ctx 被取消（停止或关闭）时不执行，直接记为 canceled。
func (r *Runner) runTarget(ctx context.Context, t store.Task, tg target, skipGuard bool, approved int64, ts *taskState) store.Run {
	lock := r.repoLock(tg.lockKey)
	locked := lock.lock(ctx) == nil
	if locked {
		defer lock.unlock()
	}

	// 记录写入不随关闭而取消，保证运行记录完整。
	recCtx := context.WithoutCancel(ctx)
	prev := r.prevStatus(recCtx, t.ID, tg, ts)
	run := store.Run{TaskID: t.ID, RepoID: tg.id, TargetKind: tg.kind, StartedAt: time.Now()}
	runID, err := r.st.StartRunTarget(recCtx, t.ID, tg.kind, tg.id)
	if err != nil {
		slog.Error("runner: start run record", "task", t.ID, "target", tg.lockKey, "err", err)
		return store.Run{Status: backup.StatusFailed, Message: err.Error()}
	}
	run.ID = runID

	if !locked {
		run.Status, run.Message = backup.StatusCanceled, "已取消"
	} else if tg.kind == TargetEndpoint {
		r.execMirror(ctx, t, tg, skipGuard, approved, ts, &run)
	} else {
		r.execBackup(ctx, t, tg, skipGuard, ts, &run)
	}
	if run.Status == backup.StatusCanceled && ctx.Err() != nil {
		run.Message = "已取消" // 用户停止或关闭：错误文本只是 context canceled，对用户无信息量
	}

	fin := time.Now()
	run.FinishedAt = &fin
	if err := r.st.FinishRun(recCtx, run); err != nil {
		slog.Error("runner: finish run record", "task", t.ID, "target", tg.lockKey, "err", err)
	}
	if _, err := r.st.PruneRuns(recCtx, t.ID, runsKeep); err != nil {
		slog.Warn("runner: prune old runs", "task", t.ID, "err", err)
	}

	r.mu.Lock()
	ts.prev[tg.lockKey] = run.Status
	if run.Status == backup.StatusBlocked {
		if ts.blockedTargets == nil {
			ts.blockedTargets = map[string]int64{}
		}
		if _, ok := ts.blockedTargets[tg.lockKey]; !ok {
			ts.blockedTargets[tg.lockKey] = 0 // 备份目标；镜像目标的 D 已由 execMirror 写入
		}
	} else {
		delete(ts.blockedTargets, tg.lockKey)
	}
	r.mu.Unlock()
	r.publish(Event{Task: t, TargetKind: tg.kind, TargetID: tg.id, TargetName: r.targetName(recCtx, tg),
		Run: run, PrevStatus: prev})
	return run
}

// execBackup 执行备份并（无论结果如何）应用保留策略，把结果填入 run。
func (r *Runner) execBackup(ctx context.Context, t store.Task, tg target, skipGuard bool, ts *taskState, run *store.Run) {
	res := r.exec(ctx, t, tg.id, backup.RunOptions{SkipGuard: skipGuard}, func(p backup.Progress) {
		r.mu.Lock()
		ts.progress = &p
		r.mu.Unlock()
	})
	if res.Status == "" {
		res.Status = backup.StatusFailed
	}
	msgs := messages(res.Message, res.Err)

	// 无论结果如何都应用保留策略（裁定 R9）：Retention 为 nil 时只清理过期的未完成快照。
	if ctx.Err() == nil {
		if _, err := r.retain(ctx, t, tg.id); err != nil {
			slog.Warn("runner: apply retention", "task", t.ID, "repo", tg.id, "err", err)
			msgs = append(msgs, "retention: "+err.Error())
		}
	}

	run.Status, run.Files, run.Bytes, run.ErrorCount = res.Status, res.Files, res.Bytes, res.ErrorCount
	run.Message, run.FailedPaths, run.SnapshotID = strings.Join(msgs, "; "), res.FailedPaths, res.SnapshotID
}

// execMirror 执行镜像，把结果填入 run（Files 为传输的文件数）。
func (r *Runner) execMirror(ctx context.Context, t store.Task, tg target, skipGuard bool, approved int64, ts *taskState, run *store.Run) {
	res := r.mirrorExec(ctx, t, tg.mirror, skipGuard, approved, func(p mirror.Progress) {
		r.mu.Lock()
		ts.mirrorProgress = &p
		r.mu.Unlock()
	})
	if res.Status == "" {
		res.Status = mirror.StatusFailed
	}
	if res.Status == mirror.StatusBlocked {
		r.mu.Lock()
		if ts.blockedTargets == nil {
			ts.blockedTargets = map[string]int64{}
		}
		ts.blockedTargets[tg.lockKey] = res.PlannedDeletes
		r.mu.Unlock()
	}
	run.Status, run.Files, run.Bytes = res.Status, res.Transferred, res.Bytes
	run.ErrorCount, run.FailedPaths = res.ErrorCount, res.FailedPaths
	if res.Err != nil && run.ErrorCount == 0 {
		run.ErrorCount = 1
	}
	if len(res.FailedPaths) > 0 {
		// 消息已以首个逐文件错误开头；rclone 的最终错误多是连带结果（如目录时间设置失败），不再附加。
		run.Message = res.Message
	} else {
		run.Message = strings.Join(messages(res.Message, res.Err), "; ")
	}
}

// messages 返回面向用户的说明与错误文本；错误文本已包含在说明中时不重复。
func messages(msg string, err error) []string {
	var out []string
	if msg != "" {
		out = append(out, msg)
	}
	if err != nil && !strings.Contains(msg, err.Error()) {
		out = append(out, err.Error())
	}
	return out
}

// prevStatus 返回任务在目标上的上一次运行状态：优先用内存记录，否则从运行记录查找
// （运行记录只保存端点 ID，因此按 类型 + ID 匹配）。
func (r *Runner) prevStatus(ctx context.Context, taskID string, tg target, ts *taskState) string {
	r.mu.Lock()
	if ts.prev == nil {
		ts.prev = map[string]string{}
	}
	s, ok := ts.prev[tg.lockKey]
	r.mu.Unlock()
	if ok {
		return s
	}
	runs, err := r.st.ListRuns(ctx, taskID, 200, 0)
	if err != nil {
		slog.Warn("runner: load previous run", "task", taskID, "err", err)
		return ""
	}
	for _, run := range runs {
		if run.TargetKind == tg.kind && run.RepoID == tg.id && run.Status != "running" {
			return run.Status
		}
	}
	return ""
}

// targetName 返回目标的展示名：仓库名，或 "<端点名>/<子路径>"；查不到时用 ID。
func (r *Runner) targetName(ctx context.Context, tg target) string {
	if tg.kind == TargetEndpoint {
		name := tg.id
		if ep, err := r.st.GetEndpoint(ctx, tg.id); err == nil {
			name = ep.Name
		}
		if tg.mirror.SubPath == "" {
			return name
		}
		return name + "/" + tg.mirror.SubPath
	}
	if rp, err := r.st.GetRepo(ctx, tg.id); err == nil {
		return rp.Name
	}
	return tg.id
}

// statusRank 是汇总时的严重程度：failed > blocked > partial > canceled > success。
var statusRank = map[string]int{
	backup.StatusSuccess:  0,
	backup.StatusCanceled: 1,
	backup.StatusPartial:  2,
	backup.StatusBlocked:  3,
	backup.StatusFailed:   4,
}

// aggregate 把各目标的状态汇总为任务状态：
//   - 全部相同取该状态；
//   - 否则取最严重者（failed > blocked > partial > canceled > success），
//     但有目标成功（success/partial）时 failed 按 partial 计——沿用 M1"部分目标失败为 partial"的规则。
//
// 因此 success+failed → partial，success+blocked → blocked，failed+blocked → failed，
// success+canceled → canceled（关闭时中断的运行）。blocked 需要用户确认，排在 partial 之前。
func aggregate(statuses []string) string {
	same, anyOK := true, false
	for _, s := range statuses {
		if s != statuses[0] {
			same = false
		}
		if s == backup.StatusSuccess || s == backup.StatusPartial {
			anyOK = true
		}
	}
	if same {
		return statuses[0]
	}
	worst := ""
	for _, s := range statuses {
		if s == backup.StatusFailed && anyOK {
			s = backup.StatusPartial
		}
		if worst == "" || statusRank[s] > statusRank[worst] {
			worst = s
		}
	}
	return worst
}

// targetLock 是可随 ctx 放弃等待的互斥锁（容量 1 的通道）：
// 运行在等锁时被停止，不必等持锁的任务结束。
type targetLock chan struct{}

// lock 获取锁；ctx 先被取消时放弃并返回 ctx.Err()。
func (l targetLock) lock(ctx context.Context) error {
	select {
	case l <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (l targetLock) unlock() { <-l }

// repoLock 返回目标的锁：仓库 ID（备份与维护共享）或镜像目标 "endpoint:<id>:<subPath>"。
func (r *Runner) repoLock(repoID string) targetLock {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.repoLocks[repoID]
	if !ok {
		l = make(targetLock, 1)
		r.repoLocks[repoID] = l
	}
	return l
}

// maintainDue 为到期的维护者仓库启动维护。首次在启动后 maintenanceFirstDelay 执行，之后每 maintenanceInterval 一次。
func (r *Runner) maintainDue(ctx context.Context) {
	repos, err := r.st.ListRepos(ctx)
	if err != nil {
		if ctx.Err() == nil {
			slog.Error("runner: list repos", "err", err)
		}
		return
	}
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rp := range repos {
		if !rp.Maintainer {
			continue
		}
		due, ok := r.maintNext[rp.ID]
		if !ok {
			r.maintNext[rp.ID] = now.Add(maintenanceFirstDelay)
			continue
		}
		if now.Before(due) || r.maintRunning[rp.ID] || r.stopped || ctx.Err() != nil {
			continue
		}
		r.maintNext[rp.ID] = now.Add(maintenanceInterval)
		r.maintRunning[rp.ID] = true
		r.wg.Add(1)
		go func(id string) {
			defer r.wg.Done()
			r.runMaintenance(ctx, id)
			if r.verifyDue(ctx, id) {
				r.runVerify(ctx, id)
			}
			r.mu.Lock()
			delete(r.maintRunning, id)
			r.mu.Unlock()
		}(rp.ID)
	}
}

// runMaintenance 在持有仓库锁的情况下执行一次维护（等待该仓库上正在运行的备份结束）。
func (r *Runner) runMaintenance(ctx context.Context, repoID string) {
	lock := r.repoLock(repoID)
	if lock.lock(ctx) != nil {
		return
	}
	defer lock.unlock()
	if err := r.maintain(ctx, repoID); err != nil && ctx.Err() == nil {
		slog.Error("runner: maintenance", "repo", repoID, "err", err)
	}
}
