package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huanfeng/starfilesync/internal/backup"
	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/mirror"
	"github.com/huanfeng/starfilesync/internal/schedule"
	"github.com/huanfeng/starfilesync/internal/store"
	"github.com/huanfeng/starfilesync/internal/watch"
)

// fakeClock 是可手动推进的时钟。
type fakeClock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *fakeClock {
	return &fakeClock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func openStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "starfilesync.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func putTask(t *testing.T, st *store.Store, tk store.Task) {
	t.Helper()
	if tk.SourcePath == "" {
		tk.SourcePath = "/src/" + tk.ID
	}
	if tk.Name == "" {
		tk.Name = tk.ID
	}
	if tk.Schedule.Kind == "" {
		tk.Schedule = schedule.Spec{Kind: schedule.KindManual}
	}
	if err := st.PutTask(context.Background(), tk); err != nil {
		t.Fatalf("PutTask: %v", err)
	}
}

// newTestRunner 创建使用 fake 执行器的 Runner（保留策略与维护默认为空操作），并在测试结束时停止。
func newTestRunner(t *testing.T, st *store.Store, now func() time.Time, exec execFunc) (*Runner, context.Context) {
	t.Helper()
	r := New(st, nil, now)
	r.exec = exec
	r.retain = func(context.Context, store.Task, string) (int, error) { return 0, nil }
	r.maintain = func(context.Context, string) error { return nil }
	r.verify = func(context.Context, string) (backup.VerifyResult, error) { return backup.VerifyResult{}, nil }
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		r.Wait()
	})
	return r, ctx
}

func success(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
	return backup.Result{Status: backup.StatusSuccess}
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(2 * time.Millisecond)
	}
}

func statusOf(r *Runner, id string) (TaskStatus, bool) {
	for _, s := range r.Status() {
		if s.TaskID == id {
			return s, true
		}
	}
	return TaskStatus{}, false
}

func runsOf(t *testing.T, st *store.Store, taskID string) []store.Run {
	t.Helper()
	runs, err := st.ListRuns(context.Background(), taskID, 0, 0)
	if err != nil {
		t.Fatalf("ListRuns: %v", err)
	}
	return runs
}

func finishedRuns(t *testing.T, st *store.Store, taskID string) int {
	n := 0
	for _, r := range runsOf(t, st, taskID) {
		if r.Status != "running" {
			n++
		}
	}
	return n
}

func TestRunner_CoalesceWhileRunning(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})

	var calls atomic.Int32
	started := make(chan struct{}, 10)
	release := make(chan struct{})
	r, rctx := newTestRunner(t, st, time.Now, func(ctx context.Context, tk store.Task, repoID string, _ backup.RunOptions, p func(backup.Progress)) backup.Result {
		calls.Add(1)
		started <- struct{}{}
		<-release
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)

	r.Trigger("t1")
	<-started
	for range 3 {
		r.Trigger("t1")
	}
	if s, _ := statusOf(r, "t1"); !s.Running || !s.Pending {
		t.Errorf("status while running = %+v, want Running && Pending", s)
	}
	close(release)
	waitFor(t, "2 finished runs", func() bool { return finishedRuns(t, st, "t1") == 2 })
	time.Sleep(50 * time.Millisecond)
	if n := calls.Load(); n != 2 {
		t.Errorf("exec calls = %d, want 2 (one run + one coalesced follow-up)", n)
	}
	if s, _ := statusOf(r, "t1"); s.Running || s.Pending || s.LastStatus != backup.StatusSuccess || s.LastFinished == nil {
		t.Errorf("status after = %+v", s)
	}
}

func TestRunner_NoConcurrentSameTask(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1", "r2"}, Enabled: true})

	var active, maxActive, calls atomic.Int32
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		n := active.Add(1)
		for {
			m := maxActive.Load()
			if n <= m || maxActive.CompareAndSwap(m, n) {
				break
			}
		}
		calls.Add(1)
		time.Sleep(3 * time.Millisecond)
		active.Add(-1)
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				r.Trigger("t1")
				time.Sleep(time.Millisecond)
			}
		})
	}
	wg.Wait()
	waitFor(t, "idle", func() bool { s, _ := statusOf(r, "t1"); return !s.Running && !s.Pending })
	if m := maxActive.Load(); m != 1 {
		t.Errorf("max concurrent exec = %d, want 1", m)
	}
	if calls.Load() == 0 {
		t.Error("exec never called")
	}
}

func TestRunner_TargetsIndependent(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1", "r2", "r3"}, Enabled: true})

	var mu sync.Mutex
	var order []string
	var retained []string
	r, rctx := newTestRunner(t, st, time.Now, func(_ context.Context, _ store.Task, repoID string, _ backup.RunOptions, _ func(backup.Progress)) backup.Result {
		mu.Lock()
		order = append(order, repoID)
		mu.Unlock()
		if repoID == "r2" {
			return backup.Result{Status: backup.StatusFailed, Err: errors.New("boom")}
		}
		return backup.Result{Status: backup.StatusSuccess, SnapshotID: "s-" + repoID, Files: 3, Bytes: 12}
	})
	r.retain = func(_ context.Context, _ store.Task, repoID string) (int, error) {
		mu.Lock()
		retained = append(retained, repoID)
		mu.Unlock()
		return 0, nil
	}
	r.Start(rctx)
	r.Trigger("t1")
	waitFor(t, "3 finished runs", func() bool { return finishedRuns(t, st, "t1") == 3 })

	runs := runsOf(t, st, "t1")
	got := map[string]store.Run{}
	for _, run := range runs {
		got[run.RepoID] = run
	}
	want := map[string]string{"r1": "success", "r2": "failed", "r3": "success"}
	for repo, status := range want {
		if got[repo].Status != status {
			t.Errorf("run %s status = %q, want %q", repo, got[repo].Status, status)
		}
	}
	if got["r2"].Message == "" {
		t.Error("failed run has empty message")
	}
	if got["r1"].SnapshotID != "s-r1" || got["r1"].Files != 3 || got["r1"].Bytes != 12 {
		t.Errorf("run r1 = %+v", got["r1"])
	}
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 3 || order[0] != "r1" || order[1] != "r2" || order[2] != "r3" {
		t.Errorf("exec order = %v, want [r1 r2 r3]", order)
	}
	// 每个目标运行后都应用保留策略，无论结果如何（裁定 R9）。
	if len(retained) != 3 {
		t.Errorf("retention applied for %v, want all 3 targets", retained)
	}
	waitFor(t, "idle", func() bool { s, _ := statusOf(r, "t1"); return !s.Running })
	if s, _ := statusOf(r, "t1"); s.LastStatus != backup.StatusPartial {
		t.Errorf("LastStatus = %q, want partial (mixed target results)", s.LastStatus)
	}
}

func TestRunner_DisabledTaskNotScheduled(t *testing.T) {
	st := openStore(t)
	hourly := schedule.Spec{Kind: schedule.KindInterval, Hours: 1}
	putTask(t, st, store.Task{ID: "on", TargetRepoIDs: []string{"r1"}, Schedule: hourly, Enabled: true})
	putTask(t, st, store.Task{ID: "off", TargetRepoIDs: []string{"r1"}, Schedule: hourly, Enabled: false})
	putTask(t, st, store.Task{ID: "manual", TargetRepoIDs: []string{"r1"}, Enabled: true})

	clk := newClock()
	start := clk.Now()
	var mu sync.Mutex
	calls := map[string]int{}
	r, rctx := newTestRunner(t, st, clk.Now, func(_ context.Context, tk store.Task, _ string, _ backup.RunOptions, _ func(backup.Progress)) backup.Result {
		mu.Lock()
		calls[tk.ID]++
		mu.Unlock()
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)

	s, _ := statusOf(r, "on")
	if s.NextRun == nil || !s.NextRun.Equal(start.Add(time.Hour)) {
		t.Errorf("enabled NextRun = %v, want %v", s.NextRun, start.Add(time.Hour))
	}
	for _, id := range []string{"off", "manual"} {
		if s, ok := statusOf(r, id); !ok || s.NextRun != nil {
			t.Errorf("%s: status present=%v NextRun = %v, want nil", id, ok, s.NextRun)
		}
	}

	clk.Advance(61 * time.Minute)
	r.Reload()
	waitFor(t, "scheduled run", func() bool { return finishedRuns(t, st, "on") == 1 })
	time.Sleep(50 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if calls["off"] != 0 || calls["manual"] != 0 || calls["on"] != 1 {
		t.Errorf("calls = %v, want only on=1", calls)
	}
	if s, _ := statusOf(r, "on"); s.NextRun == nil || !s.NextRun.Equal(start.Add(2*time.Hour+time.Minute)) {
		t.Errorf("NextRun after firing = %v, want %v", s.NextRun, start.Add(2*time.Hour+time.Minute))
	}
}

func TestRunner_ReloadPicksUpChanges(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	clk := newClock()
	r, rctx := newTestRunner(t, st, clk.Now, success)
	r.Start(rctx)
	if s, _ := statusOf(r, "t1"); s.NextRun != nil {
		t.Fatalf("manual task NextRun = %v", s.NextRun)
	}

	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true,
		Schedule: schedule.Spec{Kind: schedule.KindInterval, Hours: 2}})
	putTask(t, st, store.Task{ID: "t2", TargetRepoIDs: []string{"r1"}, Enabled: true})
	r.Reload()
	waitFor(t, "reload", func() bool {
		s, _ := statusOf(r, "t1")
		_, ok := statusOf(r, "t2")
		return ok && s.NextRun != nil && s.NextRun.Equal(clk.Now().Add(2*time.Hour))
	})

	if err := st.DeleteTask(context.Background(), "t2"); err != nil {
		t.Fatalf("DeleteTask: %v", err)
	}
	r.Reload()
	waitFor(t, "removal", func() bool { _, ok := statusOf(r, "t2"); return !ok })
}

func TestRunner_StaleRunsMarkedOnStart(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	if _, err := st.StartRun(context.Background(), "t1", "r1"); err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.Start(rctx)

	runs := runsOf(t, st, "t1")
	if len(runs) != 1 || runs[0].Status != "failed" {
		t.Fatalf("runs = %+v, want one failed", runs)
	}
	if s, _ := statusOf(r, "t1"); s.LastStatus != "failed" || s.LastFinished == nil {
		t.Errorf("status = %+v, want LastStatus failed from history", s)
	}
}

func TestRunner_ProgressInStatus(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	reported := make(chan struct{})
	release := make(chan struct{})
	r, rctx := newTestRunner(t, st, time.Now, func(_ context.Context, _ store.Task, _ string, _ backup.RunOptions, p func(backup.Progress)) backup.Result {
		p(backup.Progress{HashedFiles: 7, CurrentPath: "a/b"})
		close(reported)
		<-release
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)
	r.Trigger("t1")
	<-reported
	s, _ := statusOf(r, "t1")
	if s.Progress == nil || s.Progress.HashedFiles != 7 || s.Progress.CurrentPath != "a/b" {
		t.Errorf("Progress = %+v", s.Progress)
	}
	close(release)
	waitFor(t, "idle", func() bool { s, _ := statusOf(r, "t1"); return !s.Running })
	if s, _ := statusOf(r, "t1"); s.Progress != nil {
		t.Errorf("Progress after run = %+v, want nil", s.Progress)
	}
}

func TestRunner_CancelStopsRunningBackup(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1", "r2"}, Enabled: true})
	started := make(chan struct{})
	var calls atomic.Int32
	var retained atomic.Int32
	r := New(st, nil, time.Now)
	r.exec = func(ctx context.Context, _ store.Task, _ string, _ backup.RunOptions, _ func(backup.Progress)) backup.Result {
		calls.Add(1)
		close(started)
		<-ctx.Done()
		return backup.Result{Status: backup.StatusCanceled, Err: ctx.Err()}
	}
	r.retain = func(context.Context, store.Task, string) (int, error) { retained.Add(1); return 0, nil }
	r.maintain = func(context.Context, string) error { return nil }
	r.verify = func(context.Context, string) (backup.VerifyResult, error) { return backup.VerifyResult{}, nil }
	ctx, cancel := context.WithCancel(context.Background())
	r.Start(ctx)
	r.Trigger("t1")
	<-started
	cancel()

	done := make(chan struct{})
	go func() { r.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("Wait did not return after cancel")
	}
	runs := runsOf(t, st, "t1")
	if len(runs) != 1 || runs[0].Status != backup.StatusCanceled {
		t.Errorf("runs = %+v, want one canceled (r2 not started)", runs)
	}
	if calls.Load() != 1 || retained.Load() != 0 {
		t.Errorf("exec calls = %d, retention calls = %d; want 1, 0", calls.Load(), retained.Load())
	}
}

func TestRunner_MaintenanceWaitsForBackup(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	started := make(chan struct{})
	release := make(chan struct{})
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		close(started)
		<-release
		return backup.Result{Status: backup.StatusSuccess}
	})
	var maintained atomic.Int32
	r.maintain = func(_ context.Context, repoID string) error {
		if repoID == "r1" {
			maintained.Add(1)
		}
		return nil
	}
	r.Start(rctx)
	r.Trigger("t1")
	<-started

	done := make(chan struct{})
	go func() { r.runMaintenance(context.Background(), "r1"); close(done) }()
	time.Sleep(50 * time.Millisecond)
	if maintained.Load() != 0 {
		t.Fatal("maintenance ran while a backup to the same repo was running")
	}
	close(release)
	<-done
	if maintained.Load() != 1 {
		t.Errorf("maintenance calls = %d, want 1", maintained.Load())
	}
}

func TestRunner_MaintenanceScheduledForMaintainerRepos(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	if err := st.PutEndpoint(ctx, endpoint.Endpoint{ID: "ep", Name: "ep", Kind: endpoint.KindLocal, Path: t.TempDir()}); err != nil {
		t.Fatalf("PutEndpoint: %v", err)
	}
	for _, rp := range []store.Repo{
		{ID: "own", Name: "own", EndpointID: "ep", Maintainer: true},
		{ID: "other", Name: "other", EndpointID: "ep", Maintainer: false},
	} {
		if err := st.PutRepo(ctx, rp); err != nil {
			t.Fatalf("PutRepo: %v", err)
		}
	}
	clk := newClock()
	r, rctx := newTestRunner(t, st, clk.Now, success)
	var mu sync.Mutex
	calls := map[string]int{}
	r.maintain = func(_ context.Context, repoID string) error {
		mu.Lock()
		calls[repoID]++
		mu.Unlock()
		return nil
	}
	count := func() map[string]int {
		mu.Lock()
		defer mu.Unlock()
		return map[string]int{"own": calls["own"], "other": calls["other"]}
	}
	r.Start(rctx)
	time.Sleep(30 * time.Millisecond)
	if c := count(); c["own"] != 0 {
		t.Fatalf("maintenance ran immediately at start: %v", c)
	}

	clk.Advance(maintenanceFirstDelay)
	r.Reload()
	waitFor(t, "first maintenance", func() bool { return count()["own"] == 1 })

	clk.Advance(time.Hour)
	r.Reload()
	time.Sleep(30 * time.Millisecond)
	if c := count(); c["own"] != 1 {
		t.Fatalf("maintenance repeated within 24h: %v", c)
	}

	clk.Advance(maintenanceInterval)
	r.Reload()
	waitFor(t, "second maintenance", func() bool { return count()["own"] == 2 })
	if c := count(); c["other"] != 0 {
		t.Errorf("maintenance ran on non-maintainer repo: %v", c)
	}
}

// 间隔调度以上次运行结束时间为基准：进程重启不会把计时清零，已逾期的任务启动后立即运行。
func TestRunner_IntervalBasedOnLastRun(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	clk := newClock()
	hourly := schedule.Spec{Kind: schedule.KindInterval, Hours: 1}
	putTask(t, st, store.Task{ID: "overdue", TargetRepoIDs: []string{"r1"}, Schedule: hourly, Enabled: true})
	putTask(t, st, store.Task{ID: "recent", TargetRepoIDs: []string{"r1"}, Schedule: hourly, Enabled: true})
	for id, ago := range map[string]time.Duration{"overdue": 2 * time.Hour, "recent": 20 * time.Minute} {
		runID, err := st.StartRun(ctx, id, "r1")
		if err != nil {
			t.Fatalf("StartRun: %v", err)
		}
		fin := clk.Now().Add(-ago)
		if err := st.FinishRun(ctx, store.Run{ID: runID, Status: "success", FinishedAt: &fin}); err != nil {
			t.Fatalf("FinishRun: %v", err)
		}
	}
	var mu sync.Mutex
	calls := map[string]int{}
	r, rctx := newTestRunner(t, st, clk.Now, func(_ context.Context, tk store.Task, _ string, _ backup.RunOptions, _ func(backup.Progress)) backup.Result {
		mu.Lock()
		calls[tk.ID]++
		mu.Unlock()
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)
	waitFor(t, "overdue run", func() bool { return finishedRuns(t, st, "overdue") == 2 })
	if s, _ := statusOf(r, "recent"); s.NextRun == nil || !s.NextRun.Equal(clk.Now().Add(40*time.Minute)) {
		t.Errorf("recent NextRun = %v, want %v", s.NextRun, clk.Now().Add(40*time.Minute))
	}
	time.Sleep(30 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if calls["overdue"] != 1 || calls["recent"] != 0 {
		t.Errorf("calls = %v, want overdue=1 recent=0", calls)
	}
}

// ---- M2：镜像目标、一次性确认、运行事件 ----

func putEndpoint(t *testing.T, st *store.Store, id, name string) {
	t.Helper()
	if err := st.PutEndpoint(context.Background(), endpoint.Endpoint{ID: id, Name: name, Kind: endpoint.KindLocal, Path: t.TempDir()}); err != nil {
		t.Fatalf("PutEndpoint: %v", err)
	}
}

// collect 订阅事件并返回读取函数。
func collect(r *Runner) func() []Event {
	var mu sync.Mutex
	var evs []Event
	r.Subscribe(func(e Event) {
		mu.Lock()
		evs = append(evs, e)
		mu.Unlock()
	})
	return func() []Event {
		mu.Lock()
		defer mu.Unlock()
		return append([]Event(nil), evs...)
	}
}

func TestRunner_MirrorTargetsIndependent(t *testing.T) {
	st := openStore(t)
	putEndpoint(t, st, "e1", "盘一")
	putEndpoint(t, st, "e2", "盘二")
	putTask(t, st, store.Task{ID: "m1", Mode: store.ModeMirror, Enabled: true, MirrorTargets: []store.MirrorTarget{
		{EndpointID: "e1", SubPath: "a"}, {EndpointID: "e2", SubPath: "b"}, {EndpointID: "e1", SubPath: "c"},
	}})

	var mu sync.Mutex
	var order []string
	var backupCalls, retained atomic.Int32
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		backupCalls.Add(1)
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.retain = func(context.Context, store.Task, string) (int, error) { retained.Add(1); return 0, nil }
	r.mirrorExec = func(_ context.Context, _ store.Task, mt store.MirrorTarget, _ bool, _ int64, p func(mirror.Progress)) mirror.Result {
		mu.Lock()
		order = append(order, mt.EndpointID+"/"+mt.SubPath)
		mu.Unlock()
		p(mirror.Progress{TransferredFiles: 1})
		if mt.EndpointID == "e2" {
			return mirror.Result{Status: mirror.StatusFailed, Message: "目标不可写", Err: errors.New("denied")}
		}
		return mirror.Result{Status: mirror.StatusSuccess, Transferred: 4, Bytes: 40}
	}
	events := collect(r)
	r.Start(rctx)
	r.Trigger("m1")
	waitFor(t, "3 finished runs", func() bool { return finishedRuns(t, st, "m1") == 3 })
	waitFor(t, "3 events", func() bool { return len(events()) == 3 })

	runs := runsOf(t, st, "m1")
	byStatus := map[string]int{}
	for _, run := range runs {
		if run.TargetKind != "endpoint" {
			t.Errorf("run %d TargetKind = %q, want endpoint", run.ID, run.TargetKind)
		}
		byStatus[run.Status]++
		if run.RepoID == "e2" {
			if run.Status != "failed" || run.ErrorCount != 1 || run.Message == "" {
				t.Errorf("e2 run = %+v, want failed with message and ErrorCount 1", run)
			}
		} else if run.Files != 4 || run.Bytes != 40 || run.ErrorCount != 0 {
			t.Errorf("run %s = %+v, want Files 4 Bytes 40", run.RepoID, run)
		}
	}
	if byStatus["success"] != 2 || byStatus["failed"] != 1 {
		t.Errorf("statuses = %v, want 2 success 1 failed", byStatus)
	}
	mu.Lock()
	if len(order) != 3 || order[0] != "e1/a" || order[1] != "e2/b" || order[2] != "e1/c" {
		t.Errorf("mirror order = %v", order)
	}
	mu.Unlock()
	if backupCalls.Load() != 0 || retained.Load() != 0 {
		t.Errorf("backup calls = %d, retention calls = %d; want 0, 0 for mirror task", backupCalls.Load(), retained.Load())
	}
	names := map[string]bool{}
	for _, e := range events() {
		names[e.TargetName] = true
		if e.TargetKind != "endpoint" || e.Task.ID != "m1" || e.Run.ID == 0 {
			t.Errorf("event = %+v", e)
		}
	}
	for _, n := range []string{"盘一/a", "盘二/b", "盘一/c"} {
		if !names[n] {
			t.Errorf("missing event for target %q; got %v", n, names)
		}
	}
	waitFor(t, "idle", func() bool { s, _ := statusOf(r, "m1"); return !s.Running })
	if s, _ := statusOf(r, "m1"); s.LastStatus != backup.StatusPartial {
		t.Errorf("LastStatus = %q, want partial", s.LastStatus)
	}
}

// 不同任务镜像到同一 端点+子路径 时互斥；同一端点的不同子路径可以并行。
func TestRunner_MirrorTargetLock(t *testing.T) {
	st := openStore(t)
	same := []store.MirrorTarget{{EndpointID: "e1", SubPath: "x"}}
	putTask(t, st, store.Task{ID: "a", Mode: store.ModeMirror, Enabled: true, MirrorTargets: same})
	putTask(t, st, store.Task{ID: "b", Mode: store.ModeMirror, Enabled: true, MirrorTargets: same})
	putTask(t, st, store.Task{ID: "c", Mode: store.ModeMirror, Enabled: true, MirrorTargets: []store.MirrorTarget{{EndpointID: "e1", SubPath: "y"}}})

	started := make(chan string, 3)
	release := make(chan struct{})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.mirrorExec = func(_ context.Context, tk store.Task, _ store.MirrorTarget, _ bool, _ int64, _ func(mirror.Progress)) mirror.Result {
		started <- tk.ID
		<-release
		return mirror.Result{Status: mirror.StatusSuccess}
	}
	r.Start(rctx)
	r.Trigger("a")
	if id := <-started; id != "a" {
		t.Fatalf("first started = %s", id)
	}
	r.Trigger("b")
	r.Trigger("c")
	select {
	case id := <-started:
		if id != "c" {
			t.Fatalf("started %s while a holds e1:x", id)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("c (different subPath) did not run in parallel")
	}
	select {
	case id := <-started:
		t.Fatalf("%s started while a holds the same target", id)
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	waitFor(t, "b finished", func() bool { return finishedRuns(t, st, "b") == 1 })
}

func TestRunner_ConfirmBypassesOnce(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	var mu sync.Mutex
	var skips []bool
	r, rctx := newTestRunner(t, st, time.Now, func(_ context.Context, _ store.Task, _ string, opt backup.RunOptions, _ func(backup.Progress)) backup.Result {
		mu.Lock()
		skips = append(skips, opt.SkipGuard)
		n := len(skips)
		mu.Unlock()
		if n == 1 {
			return backup.Result{Status: backup.StatusBlocked, Message: "文件数骤降"}
		}
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)

	r.Trigger("t1")
	waitFor(t, "run 1", func() bool { return finishedRuns(t, st, "t1") == 1 })
	if runs := runsOf(t, st, "t1"); runs[0].Status != backup.StatusBlocked {
		t.Fatalf("run 1 status = %q, want blocked", runs[0].Status)
	}
	// 记录写完后 runTask 才置 blocked 状态。
	waitFor(t, "blocked", func() bool { s, _ := statusOf(r, "t1"); return s.Blocked })
	if err := r.Confirm("t1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "run 2", func() bool { return finishedRuns(t, st, "t1") == 2 })
	r.Trigger("t1")
	waitFor(t, "run 3", func() bool { return finishedRuns(t, st, "t1") == 3 })

	mu.Lock()
	defer mu.Unlock()
	if len(skips) != 3 || skips[0] || !skips[1] || skips[2] {
		t.Errorf("SkipGuard per run = %v, want [false true false]", skips)
	}
}

// 两个镜像目标只有 A 被拦：确认后只有 A 跳过防护且删除额度受限，B 照常走防护。
func TestRunner_ConfirmBindsToBlockedTargets(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "m1", Mode: store.ModeMirror, Enabled: true, MirrorTargets: []store.MirrorTarget{
		{EndpointID: "eA"}, {EndpointID: "eB"},
	}})
	type call struct {
		ep       string
		skip     bool
		approved int64
	}
	var mu sync.Mutex
	var calls []call
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.mirrorExec = func(_ context.Context, _ store.Task, mt store.MirrorTarget, skip bool, approved int64, _ func(mirror.Progress)) mirror.Result {
		mu.Lock()
		calls = append(calls, call{mt.EndpointID, skip, approved})
		mu.Unlock()
		if !skip && mt.EndpointID == "eA" {
			return mirror.Result{Status: mirror.StatusBlocked, Message: "删除过多", PlannedDeletes: 120}
		}
		return mirror.Result{Status: mirror.StatusSuccess}
	}
	r.Start(rctx)
	r.Trigger("m1")
	waitFor(t, "run 1", func() bool { return finishedRuns(t, st, "m1") == 2 })
	waitFor(t, "blocked", func() bool { s, _ := statusOf(r, "m1"); return s.Blocked })
	if err := r.Confirm("m1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "run 2", func() bool { return finishedRuns(t, st, "m1") == 4 })
	mu.Lock()
	defer mu.Unlock()
	want := []call{{"eA", false, 0}, {"eB", false, 0}, {"eA", true, 120}, {"eB", false, 0}}
	if len(calls) != 4 {
		t.Fatalf("calls = %+v", calls)
	}
	for i, c := range want {
		if calls[i] != c {
			t.Errorf("call %d = %+v, want %+v", i, calls[i], c)
		}
	}
}

// 重启后只知道任务 blocked、不知道具体目标和 D：镜像目标不跳过防护，重新被拦后才可确认。
func TestRunner_ConfirmAfterRestartDoesNotUnguardMirror(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "m1", Mode: store.ModeMirror, Enabled: true, MirrorTargets: []store.MirrorTarget{{EndpointID: "eA"}}})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.mirrorExec = func(_ context.Context, _ store.Task, _ store.MirrorTarget, _ bool, _ int64, _ func(mirror.Progress)) mirror.Result {
		return mirror.Result{Status: mirror.StatusBlocked, Message: "删除过多", PlannedDeletes: 80}
	}
	r.Start(rctx)
	r.Trigger("m1")
	waitFor(t, "run 1", func() bool { return finishedRuns(t, st, "m1") == 1 })

	var skips []bool
	var mu sync.Mutex
	r2, rctx2 := newTestRunner(t, st, time.Now, success)
	r2.mirrorExec = func(_ context.Context, _ store.Task, _ store.MirrorTarget, skip bool, _ int64, _ func(mirror.Progress)) mirror.Result {
		mu.Lock()
		skips = append(skips, skip)
		mu.Unlock()
		return mirror.Result{Status: mirror.StatusBlocked, Message: "删除过多", PlannedDeletes: 80}
	}
	r2.Start(rctx2)
	if err := r2.Confirm("m1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "run 2", func() bool { return finishedRuns(t, st, "m1") == 2 })
	mu.Lock()
	defer mu.Unlock()
	if len(skips) != 1 || skips[0] {
		t.Fatalf("skips = %v, want [false]", skips)
	}
}

func TestRunner_ConfirmWithoutBlockedFails(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.Start(rctx)
	if err := r.Confirm("t1"); !errors.Is(err, ErrNothingToConfirm) {
		t.Fatalf("Confirm = %v, want ErrNothingToConfirm", err)
	}
	time.Sleep(100 * time.Millisecond)
	if n := finishedRuns(t, st, "t1"); n != 0 {
		t.Fatalf("runs = %d, 不应触发运行", n)
	}
}

func TestRunner_ClearBlockedDropsConfirm(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		return backup.Result{Status: backup.StatusBlocked, Message: "x"}
	})
	r.Start(rctx)
	r.Trigger("t1")
	waitFor(t, "blocked", func() bool { s, _ := statusOf(r, "t1"); return s.Blocked })
	r.ClearBlocked("t1")
	if s, _ := statusOf(r, "t1"); s.Blocked || s.BlockedMessage != "" {
		t.Fatalf("status = %+v", s)
	}
	if err := r.Confirm("t1"); !errors.Is(err, ErrNothingToConfirm) {
		t.Fatalf("Confirm = %v", err)
	}
}

func TestRunner_EventPublished(t *testing.T) {
	st := openStore(t)
	ctx := context.Background()
	putEndpoint(t, st, "ep", "ep")
	if err := st.PutRepo(ctx, store.Repo{ID: "r1", Name: "主仓库", EndpointID: "ep"}); err != nil {
		t.Fatalf("PutRepo: %v", err)
	}
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	putTask(t, st, store.Task{ID: "t2", TargetRepoIDs: []string{"r1"}, Enabled: true})
	// t2 在 r1 上有历史记录：上次为 failed。
	runID, err := st.StartRun(ctx, "t2", "r1")
	if err != nil {
		t.Fatalf("StartRun: %v", err)
	}
	if err := st.FinishRun(ctx, store.Run{ID: runID, Status: "failed"}); err != nil {
		t.Fatalf("FinishRun: %v", err)
	}

	var calls atomic.Int32
	r, rctx := newTestRunner(t, st, time.Now, func(_ context.Context, tk store.Task, _ string, _ backup.RunOptions, _ func(backup.Progress)) backup.Result {
		if tk.ID == "t1" && calls.Add(1) == 1 {
			return backup.Result{Status: backup.StatusFailed, Err: errors.New("boom")}
		}
		return backup.Result{Status: backup.StatusSuccess, Files: 2}
	})
	events := collect(r)
	r.Start(rctx)

	r.Trigger("t1")
	waitFor(t, "event 1", func() bool { return len(events()) == 1 })
	r.Trigger("t1")
	waitFor(t, "event 2", func() bool { return len(events()) == 2 })
	r.Trigger("t2")
	waitFor(t, "event 3", func() bool { return len(events()) == 3 })

	evs := events()
	want := []struct{ task, status, prev string }{
		{"t1", "failed", ""},
		{"t1", "success", "failed"},
		{"t2", "success", "failed"}, // 来自历史记录
	}
	for i, w := range want {
		e := evs[i]
		if e.Task.ID != w.task || e.Run.Status != w.status || e.PrevStatus != w.prev {
			t.Errorf("event %d = task %s status %s prev %q; want %+v", i, e.Task.ID, e.Run.Status, e.PrevStatus, w)
		}
		if e.TargetKind != "repo" || e.TargetID != "r1" || e.TargetName != "主仓库" {
			t.Errorf("event %d target = %s/%s/%s", i, e.TargetKind, e.TargetID, e.TargetName)
		}
		if e.Run.ID == 0 || e.Run.FinishedAt == nil || e.Run.TaskID != w.task {
			t.Errorf("event %d run = %+v", i, e.Run)
		}
	}
	if evs[0].Run.Message == "" {
		t.Error("failed event has empty message")
	}
}

func TestRunner_SlowSubscriberDoesNotBlock(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	starts := make(chan time.Time, 10)
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		starts <- time.Now()
		return backup.Result{Status: backup.StatusSuccess}
	})
	inSub := make(chan struct{}, 10)
	r.Subscribe(func(Event) {
		inSub <- struct{}{}
		time.Sleep(2 * time.Second)
	})
	r.Start(rctx)
	r.Trigger("t1")
	<-starts
	<-inSub // 订阅者正在 sleep
	trig := time.Now()
	r.Trigger("t1")
	select {
	case s := <-starts:
		if d := s.Sub(trig); d > 100*time.Millisecond {
			t.Errorf("next run started after %v, want < 100ms", d)
		}
	case <-time.After(time.Second):
		t.Fatal("next run blocked by slow subscriber")
	}
}

// 事件队列满时丢弃最旧的事件，发布永不阻塞。
func TestRunner_PublishDropsOldest(t *testing.T) {
	r := New(openStore(t), nil, nil)
	done := make(chan struct{})
	go func() {
		for i := range eventBuffer + 44 {
			r.publish(Event{TargetID: string(rune('a' + i%26)), Run: store.Run{ID: int64(i)}})
		}
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("publish blocked with no consumer")
	}
	if n := len(r.events); n != eventBuffer {
		t.Fatalf("queued = %d, want %d", n, eventBuffer)
	}
	if first := <-r.events; first.Run.ID != 44 {
		t.Errorf("oldest kept event = %d, want 44", first.Run.ID)
	}
}

func TestRunner_BlockedStatus(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	var calls atomic.Int32
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		if calls.Add(1) == 1 {
			return backup.Result{Status: backup.StatusBlocked, Message: "文件数从 5000 骤降到 3，已暂停"}
		}
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)
	r.Trigger("t1")
	waitFor(t, "blocked run", func() bool { return finishedRuns(t, st, "t1") == 1 })
	waitFor(t, "idle", func() bool { s, _ := statusOf(r, "t1"); return !s.Running && s.LastStatus != "" })
	s, _ := statusOf(r, "t1")
	if !s.Blocked || s.BlockedMessage != "文件数从 5000 骤降到 3，已暂停" || s.LastStatus != backup.StatusBlocked {
		t.Errorf("status = %+v, want Blocked with reason", s)
	}
	if runs := runsOf(t, st, "t1"); runs[0].Message != "文件数从 5000 骤降到 3，已暂停" {
		t.Errorf("run message = %q", runs[0].Message)
	}

	// 重启后从历史记录恢复 blocked 状态。
	r2, rctx2 := newTestRunner(t, st, time.Now, success)
	r2.Start(rctx2)
	if s, _ := statusOf(r2, "t1"); !s.Blocked || s.BlockedMessage == "" {
		t.Errorf("status after restart = %+v, want Blocked", s)
	}

	if err := r.Confirm("t1"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "confirmed run", func() bool { return finishedRuns(t, st, "t1") == 2 })
	waitFor(t, "unblocked", func() bool { s, _ := statusOf(r, "t1"); return !s.Running && !s.Blocked })
	if s, _ := statusOf(r, "t1"); s.BlockedMessage != "" || s.LastStatus != backup.StatusSuccess {
		t.Errorf("status after confirm = %+v", s)
	}
}

func TestRunner_WatchDegradedInStatus(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.Start(rctx)
	r.SetWatchDegraded("t1", true)
	if s, _ := statusOf(r, "t1"); !s.WatchDegraded {
		t.Errorf("WatchDegraded = false, want true")
	}
	r.SetWatchDegraded("t1", false)
	if s, _ := statusOf(r, "t1"); s.WatchDegraded {
		t.Errorf("WatchDegraded = true after clearing")
	}
}

func TestAggregate(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"success", "success"}, "success"},
		{[]string{"failed"}, "failed"},
		{[]string{"blocked", "blocked"}, "blocked"},
		{[]string{"success", "failed"}, "partial"},
		{[]string{"success", "blocked"}, "blocked"},
		{[]string{"failed", "blocked"}, "failed"},
		{[]string{"partial", "blocked"}, "blocked"},
		{[]string{"success", "canceled"}, "canceled"},
		{[]string{"blocked", "canceled"}, "blocked"},
		{[]string{"failed", "canceled"}, "failed"},
		{[]string{"partial", "canceled"}, "partial"},
		{[]string{"success", "failed", "blocked"}, "blocked"},
		{[]string{"success", "failed", "canceled"}, "partial"},
	}
	for _, c := range cases {
		if got := aggregate(c.in); got != c.want {
			t.Errorf("aggregate(%v) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 订阅者 panic 不影响后续事件的分发。
func TestRunner_SubscriberPanicIsolated(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.Subscribe(func(Event) { panic("boom") })
	events := collect(r)
	r.Start(rctx)
	r.Trigger("t1")
	waitFor(t, "event 1", func() bool { return len(events()) == 1 })
	r.Trigger("t1")
	waitFor(t, "event 2", func() bool { return len(events()) == 2 })
}

func shortWatch(t *testing.T) {
	t.Helper()
	old := watchDebounceDur
	watchDebounceDur = 100 * time.Millisecond
	t.Cleanup(func() { watchDebounceDur = old })
}

// touchUntil 反复写文件直到 cond 成立（监听在后台初始化，可能晚于第一次写入）。
func touchUntil(t *testing.T, dir string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; !cond(); i++ {
		if time.Now().After(deadline) {
			t.Fatal("timeout waiting for watch trigger")
		}
		os.WriteFile(filepath.Join(dir, "f.txt"), []byte(fmt.Sprint(i)), 0o644)
		time.Sleep(150 * time.Millisecond)
	}
}

func TestRunner_WatchTriggers(t *testing.T) {
	shortWatch(t)
	src := t.TempDir()
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", SourcePath: src, TargetRepoIDs: []string{"r1"}, Enabled: true, Watch: true})
	putTask(t, st, store.Task{ID: "t2", SourcePath: t.TempDir(), TargetRepoIDs: []string{"r1"}, Enabled: true})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.Start(rctx)

	touchUntil(t, src, func() bool { return finishedRuns(t, st, "t1") >= 1 })
	if n := finishedRuns(t, st, "t2"); n != 0 {
		t.Errorf("task without Watch ran %d times", n)
	}
}

func TestRunner_WatchStopsWhenDisabled(t *testing.T) {
	shortWatch(t)
	src := t.TempDir()
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", SourcePath: src, TargetRepoIDs: []string{"r1"}, Enabled: true, Watch: true})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.Start(rctx)
	touchUntil(t, src, func() bool { return finishedRuns(t, st, "t1") >= 1 })

	putTask(t, st, store.Task{ID: "t1", SourcePath: src, TargetRepoIDs: []string{"r1"}, Enabled: true, Watch: false})
	r.Reload()
	waitFor(t, "watcher stopped", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.watchers) == 0
	})
	time.Sleep(300 * time.Millisecond) // 排空已触发的运行
	before := finishedRuns(t, st, "t1")
	os.WriteFile(filepath.Join(src, "g.txt"), []byte("x"), 0o644)
	time.Sleep(500 * time.Millisecond)
	if after := finishedRuns(t, st, "t1"); after != before {
		t.Errorf("runs %d -> %d after watch disabled", before, after)
	}
}

func TestRunner_WatchDegradedPolls(t *testing.T) {
	shortWatch(t)
	old := degradedInterval
	degradedInterval = 100 * time.Millisecond
	t.Cleanup(func() { degradedInterval = old })
	src := t.TempDir()
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", SourcePath: src, TargetRepoIDs: []string{"r1"}, Enabled: true, Watch: true})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.Start(rctx)
	waitFor(t, "watcher", func() bool { r.mu.Lock(); defer r.mu.Unlock(); return len(r.watchers) == 1 })

	r.mu.Lock()
	e := r.watchers["t1"]
	r.mu.Unlock()
	r.watchDegraded("t1", e, true) // 模拟监听上报退化
	waitFor(t, "degraded flag", func() bool { s, _ := statusOf(r, "t1"); return s.WatchDegraded })
	waitFor(t, "periodic runs", func() bool { return finishedRuns(t, st, "t1") >= 3 })
}

// watch.New 启动失败（如 inotify 上限）时标记 watchDegraded 并改为定期扫描。
func TestRunner_WatchStartFailureDegrades(t *testing.T) {
	shortWatch(t)
	old, oldNew := degradedInterval, newWatcher
	degradedInterval = 100 * time.Millisecond
	newWatcher = func(string, []string, time.Duration, func(), func(bool)) (*watch.Watcher, error) {
		return nil, errors.New("inotify: too many open files")
	}
	t.Cleanup(func() { degradedInterval, newWatcher = old, oldNew })
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", SourcePath: t.TempDir(), TargetRepoIDs: []string{"r1"}, Enabled: true, Watch: true})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.Start(rctx)
	waitFor(t, "degraded flag", func() bool { s, _ := statusOf(r, "t1"); return s.WatchDegraded })
	waitFor(t, "periodic runs", func() bool { return finishedRuns(t, st, "t1") >= 3 })

	// 关闭监听后标记清除。
	putTask(t, st, store.Task{ID: "t1", SourcePath: t.TempDir(), TargetRepoIDs: []string{"r1"}, Enabled: true, Watch: false})
	r.Reload()
	waitFor(t, "flag cleared", func() bool { s, _ := statusOf(r, "t1"); return !s.WatchDegraded })
}

func TestRunner_PausedSkipsScheduledButManualRuns(t *testing.T) {
	st := openStore(t)
	hourly := schedule.Spec{Kind: schedule.KindInterval, Hours: 1}
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Schedule: hourly, Enabled: true})
	clk := newClock()
	r, rctx := newTestRunner(t, st, clk.Now, success)
	if r.Paused() {
		t.Fatal("default Paused = true")
	}
	r.SetPaused(true)
	r.Start(rctx)

	clk.Advance(61 * time.Minute)
	r.Reload()
	waitFor(t, "next run pushed", func() bool {
		s, _ := statusOf(r, "t1")
		return s.NextRun != nil && s.NextRun.After(clk.Now())
	})
	time.Sleep(50 * time.Millisecond)
	if n := finishedRuns(t, st, "t1"); n != 0 {
		t.Fatalf("paused scheduled runs = %d, want 0", n)
	}

	r.Trigger("t1") // 手动触发不受暂停影响
	waitFor(t, "manual run", func() bool { return finishedRuns(t, st, "t1") == 1 })

	r.SetPaused(false)
	clk.Advance(61 * time.Minute)
	r.Reload()
	waitFor(t, "resumed scheduled run", func() bool { return finishedRuns(t, st, "t1") == 2 })
}

func TestRunner_PausedSkipsWatch(t *testing.T) {
	shortWatch(t)
	src := t.TempDir()
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", SourcePath: src, TargetRepoIDs: []string{"r1"}, Enabled: true, Watch: true})
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.SetPaused(true)
	r.Start(rctx)

	deadline := time.Now().Add(600 * time.Millisecond)
	for i := 0; time.Now().Before(deadline); i++ {
		os.WriteFile(filepath.Join(src, "f.txt"), []byte(fmt.Sprint(i)), 0o644)
		time.Sleep(20 * time.Millisecond)
	}
	if n := finishedRuns(t, st, "t1"); n != 0 {
		t.Fatalf("paused watch runs = %d, want 0", n)
	}
	r.SetPaused(false)
	touchUntil(t, src, func() bool { return finishedRuns(t, st, "t1") >= 1 })
}

func TestRunner_LastMessage(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	var fail atomic.Bool
	fail.Store(true)
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		if fail.Load() {
			return backup.Result{Status: backup.StatusFailed, Message: "磁盘已满"}
		}
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)
	r.Trigger("t1")
	waitFor(t, "failed run", func() bool { s, _ := statusOf(r, "t1"); return !s.Running && s.LastStatus != "" })
	if s, _ := statusOf(r, "t1"); s.LastMessage != "磁盘已满" {
		t.Errorf("LastMessage = %q", s.LastMessage)
	}

	// 重启后从历史记录恢复。
	r2, rctx2 := newTestRunner(t, st, time.Now, success)
	r2.Start(rctx2)
	if s, _ := statusOf(r2, "t1"); s.LastMessage != "磁盘已满" {
		t.Errorf("LastMessage after restart = %q", s.LastMessage)
	}

	// 之后成功的运行清空。
	fail.Store(false)
	r.Trigger("t1")
	waitFor(t, "success run", func() bool { s, _ := statusOf(r, "t1"); return !s.Running && s.LastStatus == backup.StatusSuccess })
	if s, _ := statusOf(r, "t1"); s.LastMessage != "" {
		t.Errorf("LastMessage after success = %q", s.LastMessage)
	}
}

func TestRunner_LastMessagePrefersFailedTarget(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1", "r2"}, Enabled: true})
	r, rctx := newTestRunner(t, st, time.Now, func(_ context.Context, _ store.Task, repoID string, _ backup.RunOptions, _ func(backup.Progress)) backup.Result {
		if repoID == "r1" {
			return backup.Result{Status: backup.StatusSuccess, Message: "保留策略告警"}
		}
		return backup.Result{Status: backup.StatusFailed, Message: "目标不可写"}
	})
	r.Start(rctx)
	r.Trigger("t1")
	waitFor(t, "done", func() bool { s, _ := statusOf(r, "t1"); return !s.Running && s.LastStatus != "" })
	if s, _ := statusOf(r, "t1"); s.LastMessage != "目标不可写" {
		t.Errorf("LastMessage = %q, want 失败目标的消息", s.LastMessage)
	}
}

// 镜像的逐文件错误（数量、路径、首个错误）写入运行记录；已有逐文件错误时不再附加 rclone 的最终错误。
func TestRunner_MirrorRecordsPerFileErrors(t *testing.T) {
	st := openStore(t)
	putEndpoint(t, st, "e1", "盘一")
	putTask(t, st, store.Task{ID: "m1", Mode: store.ModeMirror, Enabled: true,
		MirrorTargets: []store.MirrorTarget{{EndpointID: "e1"}}})
	r, rctx := newTestRunner(t, st, time.Now, success)
	msg := "镜像失败：3001 个错误，例如 bad/u0001.dat: permission denied"
	r.mirrorExec = func(context.Context, store.Task, store.MirrorTarget, bool, int64, func(mirror.Progress)) mirror.Result {
		return mirror.Result{Status: mirror.StatusFailed, ErrorCount: 3001, FailedPaths: []string{"bad/u0001.dat", "bad/u0002.dat"},
			Message: msg, Err: errors.New("镜像失败：failed to set directory modtime")}
	}
	r.Start(rctx)
	r.Trigger("m1")
	waitFor(t, "finished run", func() bool { return finishedRuns(t, st, "m1") == 1 })
	run := runsOf(t, st, "m1")[0]
	if run.Status != "failed" || run.ErrorCount != 3001 || len(run.FailedPaths) != 2 || run.FailedPaths[0] != "bad/u0001.dat" {
		t.Errorf("run = %+v", run)
	}
	if run.Message != msg {
		t.Errorf("message = %q, want %q", run.Message, msg)
	}
}

// 每条运行记录结束后裁剪该任务的旧记录，只保留最新 runsKeep 条。
func TestRunner_PrunesOldRuns(t *testing.T) {
	old := runsKeep
	runsKeep = 3
	t.Cleanup(func() { runsKeep = old })
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	var calls atomic.Int32
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		calls.Add(1)
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)
	for i := 1; i <= 5; i++ {
		r.Trigger("t1")
		// running 在记录写完并裁剪后才清除。
		waitFor(t, fmt.Sprintf("run %d finished", i), func() bool {
			s, _ := statusOf(r, "t1")
			return calls.Load() == int32(i) && !s.Running
		})
	}
	if n := len(runsOf(t, st, "t1")); n != 3 {
		t.Errorf("runs = %d, want 3", n)
	}
}

// CancelRun 只取消当前这次运行：记录为 canceled/「已取消」，丢弃合并的待运行触发，worker 继续可用。
func TestRunner_CancelRunBackup(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1", "r2"}, Enabled: true})
	started := make(chan struct{}, 10)
	var calls atomic.Int32
	r, rctx := newTestRunner(t, st, time.Now, func(ctx context.Context, _ store.Task, _ string, _ backup.RunOptions, _ func(backup.Progress)) backup.Result {
		if calls.Add(1) > 1 {
			return backup.Result{Status: backup.StatusSuccess}
		}
		started <- struct{}{}
		<-ctx.Done()
		return backup.Result{Status: backup.StatusCanceled, Err: ctx.Err()}
	})
	r.Start(rctx)
	if r.CancelRun("t1") {
		t.Error("CancelRun on idle task = true, want false")
	}
	if r.CancelRun("nope") {
		t.Error("CancelRun on unknown task = true, want false")
	}
	r.Trigger("t1")
	<-started
	r.Trigger("t1") // 合并为一次待运行
	if s, _ := statusOf(r, "t1"); !s.Pending {
		t.Fatalf("status = %+v, want pending", s)
	}
	if !r.CancelRun("t1") {
		t.Fatal("CancelRun while running = false, want true")
	}
	waitFor(t, "idle", func() bool { s, _ := statusOf(r, "t1"); return !s.Running && s.LastStatus != "" })
	time.Sleep(50 * time.Millisecond) // 待运行触发若未丢弃，这里会开始新一次运行
	runs := runsOf(t, st, "t1")
	if len(runs) != 1 || runs[0].Status != backup.StatusCanceled || runs[0].Message != "已取消" {
		t.Fatalf("runs = %+v, want one canceled 已取消 (r2 not started, pending dropped)", runs)
	}
	if s, _ := statusOf(r, "t1"); s.Pending || s.LastStatus != backup.StatusCanceled || calls.Load() != 1 {
		t.Errorf("status = %+v calls = %d", s, calls.Load())
	}

	// worker 仍在：再次触发照常运行。
	r.Trigger("t1")
	waitFor(t, "next run (r1 + r2)", func() bool { return finishedRuns(t, st, "t1") == 3 })
}

func TestRunner_CancelRunMirror(t *testing.T) {
	st := openStore(t)
	putEndpoint(t, st, "e1", "盘一")
	putEndpoint(t, st, "e2", "盘二")
	putTask(t, st, store.Task{ID: "m1", Mode: store.ModeMirror, Enabled: true,
		MirrorTargets: []store.MirrorTarget{{EndpointID: "e1"}, {EndpointID: "e2"}}})
	started := make(chan struct{}, 10)
	var calls atomic.Int32
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.mirrorExec = func(ctx context.Context, _ store.Task, _ store.MirrorTarget, _ bool, _ int64, _ func(mirror.Progress)) mirror.Result {
		calls.Add(1)
		started <- struct{}{}
		<-ctx.Done()
		return mirror.Result{Status: mirror.StatusCanceled, Message: "已取消", Err: ctx.Err()}
	}
	r.Start(rctx)
	r.Trigger("m1")
	<-started
	if !r.CancelRun("m1") {
		t.Fatal("CancelRun = false")
	}
	waitFor(t, "idle", func() bool { s, _ := statusOf(r, "m1"); return !s.Running && s.LastStatus != "" })
	runs := runsOf(t, st, "m1")
	if len(runs) != 1 || runs[0].Status != mirror.StatusCanceled || runs[0].Message != "已取消" || calls.Load() != 1 {
		t.Fatalf("runs = %+v calls = %d, want one canceled (e2 not started)", runs, calls.Load())
	}
}

// 等待目标锁时停止：不必等持锁的任务结束，立即记一条 canceled「已取消」。
func TestRunner_CancelWhileWaitingForTargetLock(t *testing.T) {
	st := openStore(t)
	same := []store.MirrorTarget{{EndpointID: "e1", SubPath: "x"}}
	putTask(t, st, store.Task{ID: "a", Mode: store.ModeMirror, Enabled: true, MirrorTargets: same})
	putTask(t, st, store.Task{ID: "b", Mode: store.ModeMirror, Enabled: true, MirrorTargets: same})
	started := make(chan string, 3)
	release := make(chan struct{})
	defer close(release)
	r, rctx := newTestRunner(t, st, time.Now, success)
	r.mirrorExec = func(_ context.Context, tk store.Task, _ store.MirrorTarget, _ bool, _ int64, _ func(mirror.Progress)) mirror.Result {
		started <- tk.ID
		<-release
		return mirror.Result{Status: mirror.StatusSuccess}
	}
	r.Start(rctx)
	r.Trigger("a")
	<-started
	r.Trigger("b")
	waitFor(t, "b waiting", func() bool { s, _ := statusOf(r, "b"); return s.Running })
	if !r.CancelRun("b") {
		t.Fatal("CancelRun(b) = false")
	}
	waitFor(t, "b canceled", func() bool { s, _ := statusOf(r, "b"); return !s.Running })
	runs := runsOf(t, st, "b")
	if len(runs) != 1 || runs[0].Status != mirror.StatusCanceled || runs[0].Message != "已取消" {
		t.Fatalf("b runs = %+v, want one canceled 已取消", runs)
	}
	select {
	case id := <-started:
		t.Fatalf("%s started its exec", id)
	default:
	}
}

// worker 已取走触发但运行尚未开始（或已结束、尚未清理）时 running 为 false：
// 此时不算「正在运行」，CancelRun 返回 false，也不丢弃排队的触发。
func TestRunner_CancelRunRequiresRunning(t *testing.T) {
	st := openStore(t)
	r := New(st, nil, time.Now)
	canceled := false
	r.mu.Lock()
	ts := r.stateLocked("t1")
	ts.runCancel = func() { canceled = true }
	ts.trigger <- struct{}{}
	r.mu.Unlock()
	if r.CancelRun("t1") {
		t.Error("CancelRun = true while not running")
	}
	if canceled || len(ts.trigger) != 1 {
		t.Errorf("canceled = %v, pending triggers = %d; want false, 1", canceled, len(ts.trigger))
	}
}

// 运行中 Confirm 登记的批准随被丢弃的触发一起作废：否则之后某次普通运行会跳过防护。
func TestRunner_CancelRunDropsPendingConfirm(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	started := make(chan struct{}, 10)
	var mu sync.Mutex
	var skips []bool
	r, rctx := newTestRunner(t, st, time.Now, func(ctx context.Context, _ store.Task, _ string, opt backup.RunOptions, _ func(backup.Progress)) backup.Result {
		mu.Lock()
		skips = append(skips, opt.SkipGuard)
		n := len(skips)
		mu.Unlock()
		switch n {
		case 1:
			return backup.Result{Status: backup.StatusBlocked, Message: "文件数骤降"}
		case 2:
			started <- struct{}{}
			<-ctx.Done()
			return backup.Result{Status: backup.StatusCanceled, Err: ctx.Err()}
		}
		return backup.Result{Status: backup.StatusSuccess}
	})
	r.Start(rctx)
	r.Trigger("t1")
	waitFor(t, "blocked", func() bool { s, _ := statusOf(r, "t1"); return s.Blocked && !s.Running })
	r.Trigger("t1")
	<-started
	if err := r.Confirm("t1"); err != nil { // 运行中确认：批准与触发都在排队
		t.Fatal(err)
	}
	if !r.CancelRun("t1") {
		t.Fatal("CancelRun = false")
	}
	waitFor(t, "idle", func() bool { s, _ := statusOf(r, "t1"); return !s.Running && finishedRuns(t, st, "t1") == 2 })
	r.Trigger("t1")
	waitFor(t, "run 3", func() bool { return finishedRuns(t, st, "t1") == 3 })
	mu.Lock()
	defer mu.Unlock()
	if len(skips) != 3 || skips[2] {
		t.Errorf("skips = %v, want run 3 not skipping the guard", skips)
	}
}

// 只有 ctx 被取消（停止或关闭）时才把消息统一为「已取消」；执行器自行返回的 canceled 保留原消息。
func TestRunner_CanceledMessageKeptWithoutCtxCancel(t *testing.T) {
	st := openStore(t)
	putTask(t, st, store.Task{ID: "t1", TargetRepoIDs: []string{"r1"}, Enabled: true})
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, backup.RunOptions, func(backup.Progress)) backup.Result {
		return backup.Result{Status: backup.StatusCanceled, Err: errors.New("backup: upload canceled: snapshot source vanished")}
	})
	r.Start(rctx)
	r.Trigger("t1")
	waitFor(t, "run", func() bool { return finishedRuns(t, st, "t1") == 1 })
	if m := runsOf(t, st, "t1")[0].Message; m != "backup: upload canceled: snapshot source vanished" {
		t.Errorf("message = %q", m)
	}
}
