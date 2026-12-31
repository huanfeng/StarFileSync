package worker

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/huanfeng/starfilesync/internal/backup"
	"github.com/huanfeng/starfilesync/internal/blobstore"
	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/mirror"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/store"
)

// TestMain 让测试程序自身充当子进程：Client 以参数 "worker" 启动它。
func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == Command {
		switch os.Getenv("WORKER_TEST_MODE") {
		case "crash":
			os.Exit(7)
		case "hang": // 不理会 stdin 关闭
			time.Sleep(time.Hour)
		}
		os.Exit(Main())
	}
	os.Exit(m.Run())
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup 建好数据目录、一个本地端点、一个备份库和指向它的任务。
func setup(t *testing.T) (Client, store.Task, *repomgr.Manager, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	cfg := config.Config{DataDir: filepath.Join(dir, "data"), NodeName: "测试节点"}
	if err := cfg.EnsureDataDir(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	blobstore.Register(st.GetEndpoint)
	if err := st.PutEndpoint(ctx, endpoint.Endpoint{ID: "ep", Name: "本地", Kind: endpoint.KindLocal, Path: filepath.Join(dir, "dst")}); err != nil {
		t.Fatal(err)
	}
	mgr := repomgr.New(cfg, st)
	if err := mgr.Create(ctx, store.Repo{ID: "repo", Name: "库", EndpointID: "ep", SubPath: "r", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(dir, "src")
	write(t, filepath.Join(src, "中文.txt"), "hello")
	write(t, filepath.Join(src, "sub", "b.txt"), "world")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	task := store.Task{ID: "t", Name: "任务", SourcePath: src, TargetRepoIDs: []string{"repo"}, Retention: &store.Retention{KeepLatest: 1}}
	return Client{Exe: exe, DataDir: cfg.DataDir}, task, mgr, dir
}

func TestBackupRetainMaintainVerify(t *testing.T) {
	c, task, _, _ := setup(t)
	ops, ctx := c.Ops(), context.Background()

	progress := 0
	for range 2 {
		res := ops.Backup(ctx, task, "repo", backup.RunOptions{}, func(backup.Progress) { progress++ })
		if res.Status != backup.StatusSuccess || res.Files != 2 || res.SnapshotID == "" || res.Err != nil {
			t.Fatalf("备份结果 %+v", res)
		}
	}
	if progress == 0 {
		t.Error("没有收到进度")
	}
	if n, err := ops.Retain(ctx, task, "repo"); err != nil || n != 1 {
		t.Errorf("保留清理 n=%d err=%v，应删除 1 个", n, err)
	}
	if err := ops.Maintain(ctx, "repo"); err != nil {
		t.Error(err)
	}
	v, err := ops.Verify(ctx, "repo")
	if err != nil || v.Snapshots != 1 || len(v.Errors) != 0 {
		t.Errorf("校验 %+v err=%v", v, err)
	}
}

func TestOperationErrorIsReported(t *testing.T) {
	c, task, _, dir := setup(t)
	task.SourcePath = filepath.Join(dir, "不存在")
	res := c.Ops().Backup(context.Background(), task, "repo", backup.RunOptions{}, nil)
	if res.Status != backup.StatusFailed || res.Err == nil || errors.Is(res.Err, errCrashed) || !strings.Contains(res.Err.Error(), "不存在") {
		t.Fatalf("应返回源目录错误，得到 %+v", res)
	}
	if err := c.Ops().Maintain(context.Background(), "没有的库"); err == nil || errors.Is(err, errCrashed) {
		t.Fatalf("应返回仓库错误，得到 %v", err)
	}
}

// 镜像在子进程中同样保留被删除、被覆盖的旧文件，并拦截大量删除。
func TestMirrorTrashAndGuard(t *testing.T) {
	c, task, _, dir := setup(t)
	task.Mode, task.Mirror = store.ModeMirror, store.MirrorOptions{TrashDays: 30, DeleteMinFiles: 1, DeleteRatio: 0.9}
	mt := store.MirrorTarget{EndpointID: "ep", SubPath: "m"}
	run := func() mirror.Result {
		return c.Ops().Mirror(context.Background(), task, mt, false, 0, nil)
	}
	if r := run(); r.Status != mirror.StatusSuccess || r.Transferred != 2 {
		t.Fatalf("首次镜像 %+v", r)
	}
	write(t, filepath.Join(task.SourcePath, "中文.txt"), "changed content")
	if err := os.Remove(filepath.Join(task.SourcePath, "sub", "b.txt")); err != nil {
		t.Fatal(err)
	}
	if r := run(); r.Status != mirror.StatusSuccess || r.Deleted != 1 {
		t.Fatalf("第二次镜像 %+v", r)
	}
	trash := filepath.Join(dir, "dst", "m", mirror.TrashDir, time.Now().Format("2006-01-02"))
	for name, want := range map[string]string{"中文.txt": "hello", "sub/b.txt": "world"} {
		if b, err := os.ReadFile(filepath.Join(trash, name)); err != nil || string(b) != want {
			t.Errorf("回收站 %s = %q err=%v，应为 %q", name, b, err, want)
		}
	}

	// 同一天再次覆盖：回收站只留最后一次被替换的版本（README 中的说明）。
	write(t, filepath.Join(task.SourcePath, "中文.txt"), "third version of it")
	if r := run(); r.Status != mirror.StatusSuccess {
		t.Fatalf("第三次镜像 %+v", r)
	}
	if b, _ := os.ReadFile(filepath.Join(trash, "中文.txt")); string(b) != "changed content" {
		t.Errorf("回收站应为最后一次被替换的版本，得到 %q", b)
	}

	task.Mirror.DeleteRatio = 0.1
	for _, n := range []string{"1", "2", "3"} {
		write(t, filepath.Join(task.SourcePath, n), n)
	}
	run()
	for _, n := range []string{"1", "2", "3"} {
		os.Remove(filepath.Join(task.SourcePath, n))
	}
	if r := run(); r.Status != mirror.StatusBlocked || r.PlannedDeletes != 3 {
		t.Fatalf("应拦截大量删除，得到 %+v", r)
	}
}

func TestCrashIsFailure(t *testing.T) {
	c, task, _, _ := setup(t)
	t.Setenv("WORKER_TEST_MODE", "crash")
	res := c.Ops().Backup(context.Background(), task, "repo", backup.RunOptions{}, nil)
	if res.Status != backup.StatusFailed || !errors.Is(res.Err, errCrashed) {
		t.Fatalf("得到 %+v", res)
	}
	if _, err := c.Ops().Verify(context.Background(), "repo"); !errors.Is(err, errCrashed) {
		t.Fatalf("得到 %v", err)
	}
	c.Exe = filepath.Join(t.TempDir(), "none")
	if res := c.Ops().Backup(context.Background(), task, "repo", backup.RunOptions{}, nil); res.Status != backup.StatusFailed || res.Err == nil {
		t.Fatalf("程序不存在时得到 %+v", res)
	}
}

// 运行中取消：子进程收尾后报告 canceled，不保存快照。
func TestCancel(t *testing.T) {
	c, task, _, _ := setup(t)
	big := strings.Repeat("0123456789abcdef", 1<<16)
	for i := range 80 {
		write(t, filepath.Join(task.SourcePath, "big", string(rune('a'+i%26))+time.Duration(i).String()), big+time.Duration(i).String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	res := c.Ops().Backup(ctx, task, "repo", backup.RunOptions{}, func(p backup.Progress) { cancel() })
	if res.Status != backup.StatusCanceled || res.SnapshotID != "" {
		t.Fatalf("得到 %+v", res)
	}
}

func TestCancelKillsHungWorker(t *testing.T) {
	old := cancelGrace
	cancelGrace = 200 * time.Millisecond
	defer func() { cancelGrace = old }()
	c, task, _, _ := setup(t)
	t.Setenv("WORKER_TEST_MODE", "hang")
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	res := c.Ops().Backup(ctx, task, "repo", backup.RunOptions{}, nil)
	if res.Status != backup.StatusCanceled || time.Since(start) > 10*time.Second {
		t.Fatalf("得到 %+v，用时 %v", res, time.Since(start))
	}
}
