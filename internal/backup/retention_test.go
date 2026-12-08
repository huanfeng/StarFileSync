package backup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/policy"

	"github.com/huanfeng/wind-filesync/internal/store"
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

	// 关闭保留策略后，源目录级策略被清除，之后的快照全部保留。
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
	_, err = policy.GetDefinedPolicy(context.Background(), openRepo(t, m), SourceInfo(testNode, tk.SourcePath))
	if !errors.Is(err, policy.ErrPolicyNotFound) {
		t.Errorf("source policy after clearing: err = %v, want ErrPolicyNotFound", err)
	}
}
