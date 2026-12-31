package backup

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/kopia/kopia/fs"
	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/snapshotfs"

	"github.com/huanfeng/starfilesync/internal/blobstore"
	"github.com/huanfeng/starfilesync/internal/browse"
	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/store"
)

// curStore 是当前测试使用的 store；blobstore 只能注册一次 resolver，经它间接取端点。
var curStore atomic.Pointer[store.Store]

func TestMain(m *testing.M) {
	blobstore.Register(func(ctx context.Context, id string) (endpoint.Endpoint, error) {
		st := curStore.Load()
		if st == nil {
			return endpoint.Endpoint{}, errors.New("test store not set")
		}
		return st.GetEndpoint(ctx, id)
	})
	os.Exit(m.Run())
}

const (
	testNode = "node-t"
	testRepo = "r1"
)

// newManager 建一个 local 端点上的新仓库，返回 Manager。
func newManager(t *testing.T) *repomgr.Manager {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{DataDir: t.TempDir(), NodeName: testNode}
	st, err := store.Open(filepath.Join(cfg.DataDir, "starfilesync.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	curStore.Store(st)
	t.Cleanup(func() { curStore.Store(nil) })

	if err := st.PutEndpoint(ctx, endpoint.Endpoint{
		ID: "ep1", Name: "local", Kind: endpoint.KindLocal, Path: t.TempDir(),
	}); err != nil {
		t.Fatalf("PutEndpoint: %v", err)
	}
	m := repomgr.New(cfg, st)
	if err := m.Create(ctx, store.Repo{ID: testRepo, Name: "repo", EndpointID: "ep1", SubPath: "b", Password: "pw"}); err != nil {
		t.Fatalf("Create: %v", err)
	}
	return m
}

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func task(src string) store.Task {
	return store.Task{ID: "t1", Name: "t", SourcePath: src, TargetRepoIDs: []string{testRepo}, Enabled: true}
}

func openRepo(t *testing.T, m *repomgr.Manager) repo.Repository {
	t.Helper()
	rep, err := m.Open(context.Background(), testRepo)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { rep.Close(context.Background()) })
	return rep
}

func listSnapshots(t *testing.T, m *repomgr.Manager, src string) []*snapshot.Manifest {
	t.Helper()
	ctx := context.Background()
	rep, err := m.Open(ctx, testRepo)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)
	mans, err := snapshot.ListSnapshots(ctx, rep, SourceInfo(testNode, src))
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}
	sort.Slice(mans, func(i, j int) bool { return mans[i].StartTime.Before(mans[j].StartTime) })
	return mans
}

// snapshotFiles 返回快照内全部文件的相对路径（斜杠分隔）及其大小。
func snapshotFiles(t *testing.T, rep repo.Repository, man *snapshot.Manifest) map[string]int64 {
	t.Helper()
	ctx := context.Background()
	root, err := snapshotfs.SnapshotRoot(rep, man)
	if err != nil {
		t.Fatalf("SnapshotRoot: %v", err)
	}
	out := map[string]int64{}
	var walk func(d fs.Directory, prefix string)
	walk = func(d fs.Directory, prefix string) {
		err := fs.IterateEntries(ctx, d, func(_ context.Context, e fs.Entry) error {
			p := path.Join(prefix, e.Name())
			if sub, ok := e.(fs.Directory); ok {
				walk(sub, p)
				return nil
			}
			out[p] = e.Size()
			return nil
		})
		if err != nil {
			t.Fatalf("iterate %q: %v", prefix, err)
		}
	}
	walk(root.(fs.Directory), "")
	return out
}

func TestSourceInfo(t *testing.T) {
	si := SourceInfo("n1", "/data/src")
	if si.Host != "n1" || si.UserName != "starfilesync" || si.Path != "/data/src" {
		t.Errorf("SourceInfo = %+v", si)
	}
}

func TestBackup_Success(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "aaa")
	writeFile(t, filepath.Join(src, "b.txt"), "bbbb")
	writeFile(t, filepath.Join(src, "sub", "c.txt"), "ccccc")

	var calls int
	res := Run(context.Background(), m, task(src), testRepo, func(Progress) { calls++ })
	if res.Status != "success" || res.Err != nil {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
	if res.SnapshotID == "" {
		t.Error("SnapshotID empty")
	}
	if res.Files != 3 || res.Bytes != 12 {
		t.Errorf("Files/Bytes = %d/%d, want 3/12", res.Files, res.Bytes)
	}
	if calls == 0 {
		t.Error("onProgress never called (final call expected)")
	}
	mans := listSnapshots(t, m, src)
	if len(mans) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(mans))
	}
	if string(mans[0].ID) != res.SnapshotID {
		t.Errorf("snapshot id = %s, result = %s", mans[0].ID, res.SnapshotID)
	}
}

func TestBackup_NilProgressOK(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "aaa")
	if res := Run(context.Background(), m, task(src), testRepo, nil); res.Status != "success" {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
}

func TestBackup_Incremental(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "aaa")
	writeFile(t, filepath.Join(src, "b.txt"), "bbbb")
	writeFile(t, filepath.Join(src, "c.txt"), "ccccc")

	if res := Run(context.Background(), m, task(src), testRepo, nil); res.Status != "success" {
		t.Fatalf("run1: %q %v", res.Status, res.Err)
	}
	writeFile(t, filepath.Join(src, "c.txt"), "changed content")
	res := Run(context.Background(), m, task(src), testRepo, nil)
	if res.Status != "success" {
		t.Fatalf("run2: %q %v", res.Status, res.Err)
	}
	// 增量运行的统计必须是快照中的文件总数，而不只是本次新哈希的文件（裁定 R10）。
	if res.Files != 3 || res.Bytes != 3+4+15 {
		t.Errorf("run2 Files/Bytes = %d/%d, want 3/22", res.Files, res.Bytes)
	}
	mans := listSnapshots(t, m, src)
	if len(mans) != 2 {
		t.Fatalf("snapshots = %d, want 2", len(mans))
	}
	if got := mans[1].Stats.CachedFiles; got < 2 {
		t.Errorf("second snapshot CachedFiles = %d, want >= 2", got)
	}
}

func TestBackup_MissingSourceFailsWithoutSnapshot(t *testing.T) {
	m := newManager(t)
	src := filepath.Join(t.TempDir(), "nope")
	res := Run(context.Background(), m, task(src), testRepo, nil)
	if res.Status != "failed" || res.Err == nil {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
	if n := len(listSnapshots(t, m, src)); n != 0 {
		t.Errorf("snapshots = %d, want 0", n)
	}
}

func TestBackup_EmptySourceRootFails(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	res := Run(context.Background(), m, task(src), testRepo, nil)
	if res.Status != "failed" || res.Err == nil || !strings.Contains(res.Err.Error(), "source is empty") {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
	if n := len(listSnapshots(t, m, src)); n != 0 {
		t.Errorf("snapshots = %d, want 0", n)
	}
}

func TestBackup_UnknownRepoFails(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), "aaa")
	res := Run(context.Background(), m, task(src), "no-such-repo", nil)
	if res.Status != "failed" || res.Err == nil {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
}

func TestBackup_UnreadableFilePartial(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can read chmod 000 files")
	}
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "ok.txt"), "fine")
	writeFile(t, filepath.Join(src, "sub", "ok2.txt"), "fine2")
	bad := filepath.Join(src, "sub", "secret.txt")
	writeFile(t, bad, "nope")
	if err := os.Chmod(bad, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(bad, 0o644) })

	res := Run(context.Background(), m, task(src), testRepo, nil)
	if res.Status != "partial" {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
	if res.ErrorCount != 1 {
		t.Errorf("ErrorCount = %d, want 1", res.ErrorCount)
	}
	if !slices.ContainsFunc(res.FailedPaths, func(p string) bool { return strings.HasSuffix(p, "secret.txt") }) {
		t.Errorf("FailedPaths = %v, want secret.txt", res.FailedPaths)
	}
	mans := listSnapshots(t, m, src)
	if len(mans) != 1 || string(mans[0].ID) != res.SnapshotID {
		t.Fatalf("snapshots = %d (id %q)", len(mans), res.SnapshotID)
	}
	files := snapshotFiles(t, openRepo(t, m), mans[0])
	for _, p := range []string{"ok.txt", "sub/ok2.txt"} {
		if _, ok := files[p]; !ok {
			t.Errorf("snapshot missing %s; got %v", p, files)
		}
	}
}

func TestBackup_Excludes(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "keep.txt"), "k")
	writeFile(t, filepath.Join(src, "junk.tmp"), "j")
	writeFile(t, filepath.Join(src, "sub", "x.tmp"), "x")
	writeFile(t, filepath.Join(src, "sub", "y.go"), "y")
	writeFile(t, filepath.Join(src, "node_modules", "pkg", "index.js"), "n")
	writeFile(t, filepath.Join(src, "sub", "node_modules", "z.js"), "z")

	tk := task(src)
	tk.Excludes = []string{"*.tmp", "node_modules/"}
	res := Run(context.Background(), m, tk, testRepo, nil)
	if res.Status != "success" {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
	mans := listSnapshots(t, m, src)
	if len(mans) != 1 {
		t.Fatalf("snapshots = %d", len(mans))
	}
	files := snapshotFiles(t, openRepo(t, m), mans[0])
	var names []string
	for p := range files {
		names = append(names, p)
	}
	sort.Strings(names)
	want := []string{"keep.txt", "sub/y.go"}
	if !slices.Equal(names, want) {
		t.Errorf("snapshot files = %v, want %v", names, want)
	}
}

func TestBackup_ResumesAfterCancel(t *testing.T) {
	if testing.Short() {
		t.Skip("64MiB upload")
	}
	const size = 64 << 20
	m := newManager(t)
	src := t.TempDir()
	buf := make([]byte, size)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, "big.bin"), string(buf))

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	res := Run(ctx, m, task(src), testRepo, func(p Progress) {
		if p.UploadedBytes > 8<<20 {
			cancel()
		}
	})
	if res.Status != "canceled" || res.Err == nil {
		t.Fatalf("run1 Status = %q, Err = %v", res.Status, res.Err)
	}
	if n := len(listSnapshots(t, m, src)); n != 0 {
		t.Fatalf("canceled run saved %d snapshots", n)
	}

	var uploaded int64
	res = Run(context.Background(), m, task(src), testRepo, func(p Progress) { uploaded = p.UploadedBytes })
	if res.Status != "success" {
		t.Fatalf("run2 Status = %q, Err = %v", res.Status, res.Err)
	}
	// 第一次取消前已刷出的内容应被复用，第二次上传量明显小于整个文件。
	if uploaded >= size*7/8 {
		t.Errorf("run2 UploadedBytes = %d, want well below %d (content reuse)", uploaded, size)
	}
	t.Logf("run2 UploadedBytes = %d", uploaded)
	mans := listSnapshots(t, m, src)
	if len(mans) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(mans))
	}
	files := snapshotFiles(t, openRepo(t, m), mans[0])
	if files["big.bin"] != size {
		t.Errorf("big.bin size in snapshot = %d, want %d", files["big.bin"], size)
	}
	// 内容必须与源一致（续传复用的块不能损坏文件）。
	r, _, err := browse.OpenFile(context.Background(), m, testRepo, string(mans[0].ID), "big.bin")
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		t.Fatalf("read snapshot file: %v", err)
	}
	if got, want := h.Sum(nil), sha256.Sum256(buf); !bytes.Equal(got, want[:]) {
		t.Errorf("big.bin sha256 = %x, want %x", got, want)
	}
}

// 上传期间按哈希文件数中途 Flush（限制内存中的内容索引），快照与内容不受影响。
func TestBackup_PeriodicFlush(t *testing.T) {
	oldEvery, oldHook := flushEveryFiles, periodicFlushHook
	t.Cleanup(func() { flushEveryFiles, periodicFlushHook = oldEvery, oldHook })
	flushEveryFiles = 5
	var flushes, failures atomic.Int64
	periodicFlushHook = func(err error) {
		flushes.Add(1)
		if err != nil {
			failures.Add(1)
		}
	}

	m := newManager(t)
	src := t.TempDir()
	const n = 40
	for i := range n {
		writeFile(t, filepath.Join(src, "d", strconv.Itoa(i)+".txt"), strings.Repeat("x", i+1))
	}
	res := Run(context.Background(), m, task(src), testRepo, nil)
	if res.Status != StatusSuccess {
		t.Fatalf("Run: %q %v", res.Status, res.Err)
	}
	if flushes.Load() == 0 {
		t.Error("no periodic flush happened")
	}
	if failures.Load() != 0 {
		t.Errorf("periodic flush failed %d times", failures.Load())
	}
	mans := listSnapshots(t, m, src)
	if len(mans) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(mans))
	}
	files := snapshotFiles(t, openRepo(t, m), mans[0])
	if len(files) != n {
		t.Fatalf("snapshot files = %d, want %d", len(files), n)
	}
	for i := range n {
		if got := files["d/"+strconv.Itoa(i)+".txt"]; got != int64(i+1) {
			t.Errorf("d/%d.txt size = %d, want %d", i, got, i+1)
		}
	}
}

// addSourceEndpoint 在当前 store 中登记一个 rclone local 源端点（路径 dir），返回它。
func addSourceEndpoint(t *testing.T, dir string) endpoint.Endpoint {
	t.Helper()
	ep := endpoint.Endpoint{ID: "srcep", Name: "源端点", Kind: endpoint.KindLocal, Path: dir}
	if err := curStore.Load().PutEndpoint(context.Background(), ep); err != nil {
		t.Fatalf("PutEndpoint: %v", err)
	}
	return ep
}

func remoteTask(ep endpoint.Endpoint, sub string) store.Task {
	tk := task(sub)
	tk.SourceEndpointID = ep.ID
	return tk
}

func TestSourceKey(t *testing.T) {
	abs, _ := filepath.Abs("rel/dir")
	if got := SourceKey(store.Task{SourcePath: "rel/dir"}, nil); got != abs {
		t.Errorf("local SourceKey = %q, want %q", got, abs)
	}
	ep := &endpoint.Endpoint{ID: "e1", Name: "n"}
	for in, want := range map[string]string{"": "e1:/", "a/b/": "e1:/a/b", "/a//b": "e1:/a/b"} {
		if got := SourceKey(store.Task{SourceEndpointID: "e1", SourcePath: in}, ep); got != want {
			t.Errorf("SourceKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestBackup_RemoteSource(t *testing.T) {
	m := newManager(t)
	dir := t.TempDir()
	payload := strings.Repeat("remote-data-", 5000)
	writeFile(t, filepath.Join(dir, "data", "x.txt"), payload)
	writeFile(t, filepath.Join(dir, "data", "sub", "y.txt"), "yy")
	writeFile(t, filepath.Join(dir, "other.txt"), "not in source")
	ep := addSourceEndpoint(t, dir)
	tk := remoteTask(ep, "data")

	res := RunWith(context.Background(), m, tk, testRepo, RunOptions{}, nil)
	if res.Status != StatusSuccess || res.Err != nil {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
	if res.Files != 2 || res.Bytes != int64(len(payload)+2) {
		t.Errorf("Files/Bytes = %d/%d", res.Files, res.Bytes)
	}
	mans := listSnapshots(t, m, SourceKey(tk, &ep))
	if len(mans) != 1 || string(mans[0].ID) != res.SnapshotID {
		t.Fatalf("snapshots = %d (id %q)", len(mans), res.SnapshotID)
	}
	r, _, err := browse.OpenFile(context.Background(), m, testRepo, res.SnapshotID, "x.txt")
	if err != nil {
		t.Fatalf("OpenFile: %v", err)
	}
	defer r.Close()
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		t.Fatal(err)
	}
	if got, want := h.Sum(nil), sha256.Sum256([]byte(payload)); !bytes.Equal(got, want[:]) {
		t.Errorf("x.txt sha256 = %x, want %x", got, want)
	}

	// 第二次运行为增量：文件元数据未变，应全部命中缓存。
	res = RunWith(context.Background(), m, tk, testRepo, RunOptions{}, nil)
	if res.Status != StatusSuccess {
		t.Fatalf("run2: %q %v", res.Status, res.Err)
	}
	mans = listSnapshots(t, m, SourceKey(tk, &ep))
	if len(mans) != 2 || mans[1].Stats.CachedFiles != 2 {
		t.Errorf("run2 snapshots = %d, CachedFiles = %d", len(mans), mans[len(mans)-1].Stats.CachedFiles)
	}
}

func TestBackup_RemoteSourceEmptyFails(t *testing.T) {
	m := newManager(t)
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	ep := addSourceEndpoint(t, dir)
	tk := remoteTask(ep, "data")
	res := RunWith(context.Background(), m, tk, testRepo, RunOptions{}, nil)
	if res.Status != StatusFailed || !errors.Is(res.Err, ErrSourceEmpty) {
		t.Fatalf("Status = %q, Err = %v", res.Status, res.Err)
	}
	if n := len(listSnapshots(t, m, SourceKey(tk, &ep))); n != 0 {
		t.Errorf("snapshots = %d, want 0", n)
	}

	// 不存在的子路径同样失败。
	res = RunWith(context.Background(), m, remoteTask(ep, "missing"), testRepo, RunOptions{}, nil)
	if res.Status != StatusFailed || res.Err == nil {
		t.Fatalf("missing: Status = %q, Err = %v", res.Status, res.Err)
	}
	// 未知的源端点失败。
	tk.SourceEndpointID = "no-such"
	if res := RunWith(context.Background(), m, tk, testRepo, RunOptions{}, nil); res.Status != StatusFailed || res.Err == nil {
		t.Fatalf("unknown ep: Status = %q, Err = %v", res.Status, res.Err)
	}
}

// makeFiles 在 dir/f 下写 n 个小文件。
func makeFiles(t *testing.T, dir string, n int) {
	t.Helper()
	d := filepath.Join(dir, "f")
	if err := os.MkdirAll(d, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := range n {
		if err := os.WriteFile(filepath.Join(d, strconv.Itoa(i)), []byte(strconv.Itoa(i)), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// shrinkTo 删除 dir/f 下编号 >= keep 的文件。
func shrinkTo(t *testing.T, dir string, keep, total int) {
	t.Helper()
	for i := keep; i < total; i++ {
		if err := os.Remove(filepath.Join(dir, "f", strconv.Itoa(i))); err != nil {
			t.Fatal(err)
		}
	}
}

func TestBackup_ShrinkGuardBlocks(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	makeFiles(t, src, 1200)
	if res := Run(context.Background(), m, task(src), testRepo, nil); res.Status != StatusSuccess {
		t.Fatalf("run1: %q %v", res.Status, res.Err)
	}
	shrinkTo(t, src, 50, 1200)

	res := Run(context.Background(), m, task(src), testRepo, nil)
	if res.Status != StatusBlocked || res.Err != nil {
		t.Fatalf("run2 Status = %q, Err = %v", res.Status, res.Err)
	}
	if res.SnapshotID != "" {
		t.Errorf("blocked run SnapshotID = %q", res.SnapshotID)
	}
	for _, s := range []string{"1200", "50"} {
		if !strings.Contains(res.Message, s) {
			t.Errorf("Message %q lacks %s", res.Message, s)
		}
	}
	if n := len(listSnapshots(t, m, src)); n != 1 {
		t.Errorf("snapshots = %d, want 1", n)
	}
}

func TestBackup_ShrinkGuardSkipped(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	makeFiles(t, src, 1200)
	if res := Run(context.Background(), m, task(src), testRepo, nil); res.Status != StatusSuccess {
		t.Fatalf("run1: %q %v", res.Status, res.Err)
	}
	shrinkTo(t, src, 50, 1200)

	res := RunWith(context.Background(), m, task(src), testRepo, RunOptions{SkipGuard: true}, nil)
	if res.Status != StatusSuccess || res.SnapshotID == "" {
		t.Fatalf("run2 Status = %q, Err = %v", res.Status, res.Err)
	}
	if res.Files != 50 {
		t.Errorf("Files = %d, want 50", res.Files)
	}
	if n := len(listSnapshots(t, m, src)); n != 2 {
		t.Errorf("snapshots = %d, want 2", n)
	}
}

func TestBackup_ShrinkGuardSmallPrev(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	makeFiles(t, src, 900)
	if res := Run(context.Background(), m, task(src), testRepo, nil); res.Status != StatusSuccess {
		t.Fatalf("run1: %q %v", res.Status, res.Err)
	}
	shrinkTo(t, src, 50, 900)

	res := Run(context.Background(), m, task(src), testRepo, nil)
	if res.Status != StatusSuccess {
		t.Fatalf("run2 Status = %q, Err = %v", res.Status, res.Err)
	}
	if n := len(listSnapshots(t, m, src)); n != 2 {
		t.Errorf("snapshots = %d, want 2", n)
	}
}
