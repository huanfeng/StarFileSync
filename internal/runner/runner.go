// Package runner 负责备份任务的调度与执行：按计划或手动触发运行任务，记录每个目标的运行结果，
// 每次运行后应用保留策略，并定期对本节点维护的仓库执行 kopia 维护。
//
// 并发规则（设计 §7）：
//   - 每个任务一个 worker goroutine，同一任务绝不并发执行；
//   - 运行中再次触发只会排队一次后续运行（容量为 1 的 trigger 通道实现合并）；
//   - 一个任务的多个目标按顺序执行，某个目标失败不影响后续目标；
//   - 每个仓库一把互斥锁，由备份与维护共享，维护绝不与写同一仓库的备份同时进行。
package runner

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/huanfeng/wind-filesync/internal/backup"
	"github.com/huanfeng/wind-filesync/internal/repomgr"
	"github.com/huanfeng/wind-filesync/internal/schedule"
	"github.com/huanfeng/wind-filesync/internal/store"
)

const (
	// maintenanceInterval 是同一仓库两次维护之间的间隔。
	maintenanceInterval = 24 * time.Hour
	// maintenanceFirstDelay 是启动后第一次维护的延迟，避免与启动时的计划备份争抢。
	// kopia ModeAuto 会自行判断维护是否到期，因此启动后尽早调用一次是安全的。
	maintenanceFirstDelay = 10 * time.Minute
	// maxSleep 是调度循环两次醒来之间的最长间隔，用来容忍系统休眠、时钟跳变等情况。
	maxSleep = time.Minute
)

// execFunc 执行一次单目标备份，签名同 backup.Run（去掉 Manager）。
type execFunc func(ctx context.Context, t store.Task, repoID string, onProgress func(backup.Progress)) backup.Result

// TaskStatus 是任务的运行时状态，供 API 和托盘使用。
type TaskStatus struct {
	TaskID       string
	Running      bool
	Pending      bool // 运行中又被触发，结束后会再运行一次
	NextRun      *time.Time
	Progress     *backup.Progress // 仅运行中非 nil
	LastStatus   string           // 最近一次运行的汇总状态；没有运行过为空
	LastFinished *time.Time
}

// Runner 调度并执行备份任务。
type Runner struct {
	st  *store.Store
	now func() time.Time

	// 以下函数默认绑定到 Manager，测试中可替换。
	exec     execFunc
	retain   func(ctx context.Context, t store.Task, repoID string) (int, error)
	maintain func(ctx context.Context, repoID string) error

	reload chan struct{} // 容量 1：唤醒调度循环
	wg     sync.WaitGroup

	mu           sync.Mutex
	ctx          context.Context // Start 传入的 ctx；nil 表示尚未启动
	stopped      bool            // 调度循环已退出，不再启动新的 goroutine
	tasks        map[string]*taskState
	order        []string // Status 的输出顺序（与 store.ListTasks 一致）
	repoLocks    map[string]*sync.Mutex
	maintNext    map[string]time.Time
	maintRunning map[string]bool
}

// taskState 是单个任务的运行时状态，除 trigger 外的字段都由 Runner.mu 保护。
type taskState struct {
	trigger chan struct{} // 容量 1：触发合并
	cancel  context.CancelFunc
	started bool // worker 已启动

	enabled bool
	spec    schedule.Spec
	next    *time.Time

	running      bool
	progress     *backup.Progress
	lastStatus   string
	lastFinished *time.Time
}

// New 创建 Runner。now 为 nil 时使用 time.Now；now 只用于调度计算。
func New(st *store.Store, m *repomgr.Manager, now func() time.Time) *Runner {
	if now == nil {
		now = time.Now
	}
	return &Runner{
		st:  st,
		now: now,
		exec: func(ctx context.Context, t store.Task, repoID string, p func(backup.Progress)) backup.Result {
			return backup.Run(ctx, m, t, repoID, p)
		},
		retain: func(ctx context.Context, t store.Task, repoID string) (int, error) {
			return backup.ApplyTaskRetention(ctx, m, t, repoID)
		},
		maintain: func(ctx context.Context, repoID string) error {
			return backup.Maintain(ctx, m, repoID)
		},
		reload:       make(chan struct{}, 1),
		tasks:        map[string]*taskState{},
		repoLocks:    map[string]*sync.Mutex{},
		maintNext:    map[string]time.Time{},
		maintRunning: map[string]bool{},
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
	r.wg.Add(1)
	go r.loop(ctx)
}

// Wait 阻塞直到 Start 启动的所有 goroutine 退出（需先取消 Start 的 ctx）。
func (r *Runner) Wait() { r.wg.Wait() }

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
			TaskID:     id,
			Running:    ts.running,
			Pending:    len(ts.trigger) > 0,
			LastStatus: ts.lastStatus,
		}
		if ts.next != nil {
			n := *ts.next
			s.NextRun = &n
		}
		if ts.progress != nil {
			p := *ts.progress
			s.Progress = &p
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
}

// loadLastRunLocked 用最近一条运行记录初始化任务的 LastStatus/LastFinished。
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
			select {
			case ts.trigger <- struct{}{}:
			default:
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
		r.runTask(ctx, id, ts)
	}
}

// runTask 按顺序对任务的每个目标执行一次备份。任务配置在每次运行时从 store 重新读取。
func (r *Runner) runTask(ctx context.Context, id string, ts *taskState) {
	t, err := r.st.GetTask(ctx, id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) && ctx.Err() == nil {
			slog.Error("runner: load task", "task", id, "err", err)
		}
		return
	}
	if len(t.TargetRepoIDs) == 0 {
		return
	}

	r.mu.Lock()
	ts.running, ts.progress = true, nil
	r.mu.Unlock()

	var statuses []string
	for _, repoID := range t.TargetRepoIDs {
		if ctx.Err() != nil {
			break // 正在关闭：剩余目标不再开始
		}
		statuses = append(statuses, r.runTarget(ctx, t, repoID, ts))
	}

	fin := r.now()
	r.mu.Lock()
	ts.running, ts.progress = false, nil
	if len(statuses) > 0 {
		ts.lastStatus, ts.lastFinished = aggregate(statuses), &fin
	}
	r.mu.Unlock()
}

// runTarget 对单个目标执行备份并记录一条 Run，返回运行状态。
func (r *Runner) runTarget(ctx context.Context, t store.Task, repoID string, ts *taskState) string {
	lock := r.repoLock(repoID)
	lock.Lock()
	defer lock.Unlock()

	// 记录写入不随关闭而取消，保证运行记录完整。
	recCtx := context.WithoutCancel(ctx)
	runID, err := r.st.StartRun(recCtx, t.ID, repoID)
	if err != nil {
		slog.Error("runner: start run record", "task", t.ID, "repo", repoID, "err", err)
		return backup.StatusFailed
	}

	res := r.exec(ctx, t, repoID, func(p backup.Progress) {
		r.mu.Lock()
		ts.progress = &p
		r.mu.Unlock()
	})
	if res.Status == "" {
		res.Status = backup.StatusFailed
	}
	var msgs []string
	if res.Err != nil {
		msgs = append(msgs, res.Err.Error())
	}

	// 无论结果如何都应用保留策略（裁定 R9）：Retention 为 nil 时只清理过期的未完成快照。
	if ctx.Err() == nil {
		if _, err := r.retain(ctx, t, repoID); err != nil {
			slog.Warn("runner: apply retention", "task", t.ID, "repo", repoID, "err", err)
			msgs = append(msgs, "retention: "+err.Error())
		}
	}

	if err := r.st.FinishRun(recCtx, store.Run{
		ID:          runID,
		Status:      res.Status,
		Files:       res.Files,
		Bytes:       res.Bytes,
		ErrorCount:  res.ErrorCount,
		Message:     strings.Join(msgs, "; "),
		FailedPaths: res.FailedPaths,
		SnapshotID:  res.SnapshotID,
	}); err != nil {
		slog.Error("runner: finish run record", "task", t.ID, "repo", repoID, "err", err)
	}
	return res.Status
}

// aggregate 把各目标的状态汇总为任务状态：全部相同取该状态；有取消则为 canceled；否则 partial。
func aggregate(statuses []string) string {
	same := true
	for _, s := range statuses {
		if s == backup.StatusCanceled {
			return backup.StatusCanceled
		}
		if s != statuses[0] {
			same = false
		}
	}
	if same {
		return statuses[0]
	}
	return backup.StatusPartial
}

// repoLock 返回仓库的互斥锁（备份与维护共享）。
func (r *Runner) repoLock(repoID string) *sync.Mutex {
	r.mu.Lock()
	defer r.mu.Unlock()
	l, ok := r.repoLocks[repoID]
	if !ok {
		l = &sync.Mutex{}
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
			r.mu.Lock()
			delete(r.maintRunning, id)
			r.mu.Unlock()
		}(rp.ID)
	}
}

// runMaintenance 在持有仓库锁的情况下执行一次维护（等待该仓库上正在运行的备份结束）。
func (r *Runner) runMaintenance(ctx context.Context, repoID string) {
	lock := r.repoLock(repoID)
	lock.Lock()
	defer lock.Unlock()
	if ctx.Err() != nil {
		return
	}
	if err := r.maintain(ctx, repoID); err != nil && ctx.Err() == nil {
		slog.Error("runner: maintenance", "repo", repoID, "err", err)
	}
}
