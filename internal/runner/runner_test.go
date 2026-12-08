package runner

import (
	"context"
	"errors"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huanfeng/wind-filesync/internal/backup"
	"github.com/huanfeng/wind-filesync/internal/endpoint"
	"github.com/huanfeng/wind-filesync/internal/schedule"
	"github.com/huanfeng/wind-filesync/internal/store"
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
	st, err := store.Open(filepath.Join(t.TempDir(), "wfs.db"))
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
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() {
		cancel()
		r.Wait()
	})
	return r, ctx
}

func success(context.Context, store.Task, string, func(backup.Progress)) backup.Result {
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
	r, rctx := newTestRunner(t, st, time.Now, func(ctx context.Context, tk store.Task, repoID string, p func(backup.Progress)) backup.Result {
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
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, func(backup.Progress)) backup.Result {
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
	r, rctx := newTestRunner(t, st, time.Now, func(_ context.Context, _ store.Task, repoID string, _ func(backup.Progress)) backup.Result {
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
	r, rctx := newTestRunner(t, st, clk.Now, func(_ context.Context, tk store.Task, _ string, _ func(backup.Progress)) backup.Result {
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
	r, rctx := newTestRunner(t, st, time.Now, func(_ context.Context, _ store.Task, _ string, p func(backup.Progress)) backup.Result {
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
	r.exec = func(ctx context.Context, _ store.Task, _ string, _ func(backup.Progress)) backup.Result {
		calls.Add(1)
		close(started)
		<-ctx.Done()
		return backup.Result{Status: backup.StatusCanceled, Err: ctx.Err()}
	}
	r.retain = func(context.Context, store.Task, string) (int, error) { retained.Add(1); return 0, nil }
	r.maintain = func(context.Context, string) error { return nil }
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
	r, rctx := newTestRunner(t, st, time.Now, func(context.Context, store.Task, string, func(backup.Progress)) backup.Result {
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
	r, rctx := newTestRunner(t, st, clk.Now, func(_ context.Context, tk store.Task, _ string, _ func(backup.Progress)) backup.Result {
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
