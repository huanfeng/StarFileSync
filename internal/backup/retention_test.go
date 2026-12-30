package backup

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/policy"

	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/store"
)

// runBackups 执行 n 轮：每轮先改动 f.txt，再调用 run。
func runBackups(t *testing.T, tk store.Task, n int, run func(i int)) {
	t.Helper()
	for i := range n {
		writeFile(t, filepath.Join(tk.SourcePath, "f.txt"), fmt.Sprintf("v%d", i))
		run(i)
	}
}

func TestRetention_KeepLatest2(t *testing.T) {
	m := newManager(t)
	tk := task(t.TempDir())
	runBackups(t, tk, 4, func(int) {
		if res := Run(context.Background(), m, tk, testRepo, nil); res.Status != StatusSuccess {
			t.Fatalf("Run: %q %v", res.Status, res.Err)
		}
	})
	before := listSnapshots(t, m, tk.SourcePath)
	if len(before) != 4 {
		t.Fatalf("snapshots before = %d, want 4", len(before))
	}

	deleted, err := ApplyRetention(context.Background(), m, testRepo, SourceInfo(testNode, tk.SourcePath), store.Retention{KeepLatest: 2})
	if err != nil {
		t.Fatalf("ApplyRetention: %v", err)
	}
	if deleted != 2 {
		t.Errorf("deleted = %d, want 2", deleted)
	}
	after := listSnapshots(t, m, tk.SourcePath)
	if len(after) != 2 {
		t.Fatalf("snapshots after = %d, want 2", len(after))
	}
	for i, man := range after {
		if man.ID != before[2+i].ID {
			t.Errorf("remaining[%d] = %s, want %s (newest two)", i, man.ID, before[2+i].ID)
		}
	}
}

func TestRetention_NilKeepsAll(t *testing.T) {
	m := newManager(t)
	tk := task(t.TempDir())
	runBackups(t, tk, 10, func(int) {
		if res := Run(context.Background(), m, tk, testRepo, nil); res.Status != StatusSuccess {
			t.Fatalf("Run: %q %v", res.Status, res.Err)
		}
		// 运行器在每次运行后都应用保留策略（裁定 R9）；Retention 为 nil 时不得删除完整快照。
		if n, err := ApplyTaskRetention(context.Background(), m, tk, testRepo); err != nil || n != 0 {
			t.Fatalf("ApplyTaskRetention = %d, %v; want 0, nil", n, err)
		}
	})
	if n := len(listSnapshots(t, m, tk.SourcePath)); n != 10 {
		t.Errorf("snapshots = %d, want 10", n)
	}
}

// saveIncomplete 在仓库里保存一份 base 的副本，标记为未完成（检查点），开始时间提前 d。
func saveIncomplete(t *testing.T, rep repo.Repository, base *snapshot.Manifest, d time.Duration) {
	t.Helper()
	ctx := context.Background()
	err := repo.WriteSession(ctx, rep, repo.WriteSessionOptions{Purpose: "test"}, func(ctx context.Context, w repo.RepositoryWriter) error {
		cp := *base
		cp.ID = ""
		cp.IncompleteReason = "checkpoint"
		cp.StartTime = base.StartTime.Add(-d)
		cp.EndTime = cp.StartTime
		_, err := snapshot.SaveSnapshot(ctx, w, &cp)
		return err
	})
	if err != nil {
		t.Fatalf("save incomplete snapshot: %v", err)
	}
}

func TestRetention_NilPrunesStaleIncomplete(t *testing.T) {
	m := newManager(t)
	tk := task(t.TempDir())
	writeFile(t, filepath.Join(tk.SourcePath, "a.txt"), "a")
	res := Run(context.Background(), m, tk, testRepo, nil)
	if res.Status != StatusSuccess {
		t.Fatalf("Run: %q %v", res.Status, res.Err)
	}
	mans := listSnapshots(t, m, tk.SourcePath)
	saveIncomplete(t, openRepo(t, m), mans[0], time.Hour)
	if n := len(listSnapshots(t, m, tk.SourcePath)); n != 2 {
		t.Fatalf("snapshots = %d, want 2 (complete + checkpoint)", n)
	}

	n, err := ApplyTaskRetention(context.Background(), m, tk, testRepo)
	if err != nil || n != 1 {
		t.Fatalf("ApplyTaskRetention = %d, %v; want 1, nil", n, err)
	}
	left := listSnapshots(t, m, tk.SourcePath)
	if len(left) != 1 || string(left[0].ID) != res.SnapshotID {
		t.Fatalf("remaining = %v, want only %s", left, res.SnapshotID)
	}
}

func TestRetention_TaskPolicySetThenCleared(t *testing.T) {
	m := newManager(t)
	tk := task(t.TempDir())
	tk.Retention = &store.Retention{KeepLatest: 1}
	runBackups(t, tk, 3, func(int) {
		if res := Run(context.Background(), m, tk, testRepo, nil); res.Status != StatusSuccess {
			t.Fatalf("Run: %q %v", res.Status, res.Err)
		}
	})
	n, err := ApplyTaskRetention(context.Background(), m, tk, testRepo)
	if err != nil || n != 2 {
		t.Fatalf("ApplyTaskRetention = %d, %v; want 2, nil", n, err)
	}

	// 关闭保留策略后，源目录级保留策略改写为显式永久保留，之后的快照全部保留。
	tk.Retention = nil
	runBackups(t, tk, 3, func(int) {
		if res := Run(context.Background(), m, tk, testRepo, nil); res.Status != StatusSuccess {
			t.Fatalf("Run: %q %v", res.Status, res.Err)
		}
		if n, err := ApplyTaskRetention(context.Background(), m, tk, testRepo); err != nil || n != 0 {
			t.Fatalf("ApplyTaskRetention(nil) = %d, %v; want 0, nil", n, err)
		}
	})
	if n := len(listSnapshots(t, m, tk.SourcePath)); n != 4 {
		t.Errorf("snapshots = %d, want 4", n)
	}
	assertSourceKeepsForever(t, m, tk.SourcePath)
}

// assertSourceKeepsForever 断言来源策略显式定义为永久保留。
func assertSourceKeepsForever(t *testing.T, m *repomgr.Manager, sourcePath string) {
	t.Helper()
	p, err := policy.GetDefinedPolicy(context.Background(), openRepo(t, m), SourceInfo(testNode, sourcePath))
	if err != nil {
		t.Fatalf("source policy: %v", err)
	}
	if got := p.RetentionPolicy; !retentionEqual(got, keepForeverRetention()) {
		t.Errorf("source retention = %s, want explicit keep-forever", fmtRetention(got))
	}
}

// useKopiaDefaultGlobal 把仓库全局策略换成 kopia 自带默认策略（latest10/daily7…），
// 模拟 kopia CLI 创建、再由 starfilesync 连接的仓库。
func useKopiaDefaultGlobal(t *testing.T, m *repomgr.Manager) {
	t.Helper()
	ctx := context.Background()
	err := repo.WriteSession(ctx, openRepo(t, m), repo.WriteSessionOptions{Purpose: "test"}, func(ctx context.Context, w repo.RepositoryWriter) error {
		return policy.SetPolicy(ctx, w, policy.GlobalPolicySourceInfo, policy.DefaultPolicy)
	})
	if err != nil {
		t.Fatalf("set kopia default global policy: %v", err)
	}
}

// 全局策略是 kopia 默认（latest 10）时，未配置保留的任务仍须永久保留（C1）。
func TestRetention_NilKeepsAllUnderKopiaDefaultGlobal(t *testing.T) {
	m := newManager(t)
	useKopiaDefaultGlobal(t, m)
	tk := task(t.TempDir())
	runBackups(t, tk, 12, func(int) {
		if res := Run(context.Background(), m, tk, testRepo, nil); res.Status != StatusSuccess {
			t.Fatalf("Run: %q %v", res.Status, res.Err)
		}
		if n, err := ApplyTaskRetention(context.Background(), m, tk, testRepo); err != nil || n != 0 {
			t.Fatalf("ApplyTaskRetention = %d, %v; want 0, nil", n, err)
		}
	})
	if n := len(listSnapshots(t, m, tk.SourcePath)); n != 12 {
		t.Errorf("snapshots = %d, want 12", n)
	}
}

// 保留策略须在上传前写入源目录级策略，让 kopia 检查点自带的 expire 与官方 CLI 都遵守它（C1）。
func TestRun_WritesSourceRetentionBeforeUpload(t *testing.T) {
	m := newManager(t)
	useKopiaDefaultGlobal(t, m)
	tk := task(t.TempDir())
	writeFile(t, filepath.Join(tk.SourcePath, "a.txt"), "a")
	if res := Run(context.Background(), m, tk, testRepo, nil); res.Status != StatusSuccess {
		t.Fatalf("Run: %q %v", res.Status, res.Err)
	}
	assertSourceKeepsForever(t, m, tk.SourcePath)

	tk.Retention = &store.Retention{KeepLatest: 3, KeepDaily: 2}
	if res := Run(context.Background(), m, tk, testRepo, nil); res.Status != StatusSuccess {
		t.Fatalf("Run: %q %v", res.Status, res.Err)
	}
	p, err := policy.GetDefinedPolicy(context.Background(), openRepo(t, m), SourceInfo(testNode, tk.SourcePath))
	if err != nil {
		t.Fatalf("source policy: %v", err)
	}
	if got := p.RetentionPolicy; got.KeepLatest.OrDefault(-1) != 3 || got.KeepDaily.OrDefault(-1) != 2 || got.KeepHourly.OrDefault(-1) != 0 {
		t.Errorf("source retention = %s, want latest 3 daily 2 hourly 0", fmtRetention(got))
	}
}

func fmtRetention(r policy.RetentionPolicy) string {
	v := func(o *policy.OptionalInt) string {
		if o == nil {
			return "-"
		}
		return fmt.Sprint(int(*o))
	}
	return fmt.Sprintf("latest=%s hourly=%s daily=%s weekly=%s monthly=%s annual=%s",
		v(r.KeepLatest), v(r.KeepHourly), v(r.KeepDaily), v(r.KeepWeekly), v(r.KeepMonthly), v(r.KeepAnnual))
}

// 远端源任务的保留清理只作用于 SourceKey 对应的来源，不触碰同仓库中路径相同的本机任务。
func TestRetention_RemoteTaskUsesSourceKey(t *testing.T) {
	m := newManager(t)
	ctx := context.Background()
	local := t.TempDir()
	remoteRoot := t.TempDir()
	ep := addSourceEndpoint(t, remoteRoot)
	// 远端子路径字面上与本机任务的绝对路径相同：旧实现用 filepath.Abs(SourcePath) 会撞到本机来源。
	rt := remoteTask(ep, local)
	rt.ID = "remote"
	keep1 := store.Retention{KeepLatest: 1}
	rt.Retention = &keep1
	lt := task(local)

	for i := range 3 {
		writeFile(t, filepath.Join(local, "f.txt"), fmt.Sprintf("l%d", i))
		writeFile(t, filepath.Join(remoteRoot, local, "f.txt"), fmt.Sprintf("r%d", i))
		if res := Run(ctx, m, lt, testRepo, nil); res.Status != StatusSuccess {
			t.Fatalf("local run: %q %v", res.Status, res.Err)
		}
		if res := Run(ctx, m, rt, testRepo, nil); res.Status != StatusSuccess {
			t.Fatalf("remote run: %q %v", res.Status, res.Err)
		}
	}
	key := SourceKey(rt, &ep)
	if n := len(listSnapshots(t, m, key)); n != 3 {
		t.Fatalf("remote snapshots before = %d, want 3", n)
	}

	n, err := ApplyTaskRetention(ctx, m, rt, testRepo)
	if err != nil || n != 2 {
		t.Fatalf("ApplyTaskRetention = %d, %v; want 2, nil", n, err)
	}
	if got := len(listSnapshots(t, m, key)); got != 1 {
		t.Errorf("remote snapshots after = %d, want 1", got)
	}
	if got := len(listSnapshots(t, m, local)); got != 3 {
		t.Errorf("local task snapshots = %d, want 3 (untouched)", got)
	}
	// 本机路径上不应出现保留策略。
	rep := openRepo(t, m)
	if pol, err := policy.GetDefinedPolicy(ctx, rep, SourceInfo(testNode, local)); err == nil {
		if kl := pol.RetentionPolicy.KeepLatest; kl != nil && *kl == 1 {
			t.Errorf("remote retention leaked onto local source policy")
		}
	}
}

func TestRetention_RemoteTaskUnknownEndpointFails(t *testing.T) {
	m := newManager(t)
	tk := task("/whatever")
	tk.SourceEndpointID = "no-such"
	if _, err := ApplyTaskRetention(context.Background(), m, tk, testRepo); err == nil {
		t.Fatal("ApplyTaskRetention err = nil, want error for unknown source endpoint")
	}
}

func TestTaskSourceKey(t *testing.T) {
	m := newManager(t)
	ep := addSourceEndpoint(t, t.TempDir())
	ctx := context.Background()
	if got, err := TaskSourceKey(ctx, m, remoteTask(ep, "a/b")); err != nil || got != ep.ID+":/a/b" {
		t.Errorf("remote = %q, %v", got, err)
	}
	abs, _ := filepath.Abs("x")
	if got, err := TaskSourceKey(ctx, m, task("x")); err != nil || got != abs {
		t.Errorf("local = %q, %v", got, err)
	}
}
