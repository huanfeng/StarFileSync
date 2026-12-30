package repomgr

import (
	"context"
	"errors"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kopia/kopia/fs"
	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/maintenance"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/policy"

	"github.com/huanfeng/starfilesync/internal/blobstore"
	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/endpoint"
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

type env struct {
	cfg    config.Config
	st     *store.Store
	m      *Manager
	epRoot string // local 端点目录
}

func newEnv(t *testing.T, nodeName string) *env {
	t.Helper()
	cfg := config.Config{DataDir: t.TempDir(), NodeName: nodeName}
	st, err := store.Open(filepath.Join(cfg.DataDir, "starfilesync.db"))
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	curStore.Store(st)
	t.Cleanup(func() { curStore.Store(nil) })

	root := t.TempDir()
	if err := st.PutEndpoint(context.Background(), endpoint.Endpoint{
		ID: "ep1", Name: "local", Kind: endpoint.KindLocal, Path: root,
	}); err != nil {
		t.Fatalf("PutEndpoint: %v", err)
	}
	return &env{cfg: cfg, st: st, m: New(cfg, st), epRoot: root}
}

func testRepo(id, pw string) store.Repo {
	return store.Repo{ID: id, Name: "repo-" + id, EndpointID: "ep1", SubPath: "backup/main", Password: pw}
}

func (e *env) formatBlobPath() string {
	return filepath.Join(e.epRoot, "backup", "main", "kopia.repository.f")
}

func (e *env) configFile(id string) string {
	return filepath.Join(e.cfg.RepoConfigDir(), id+".config")
}

func TestCreate_ThenOpen(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "node-a")
	if err := e.m.Create(ctx, testRepo("r1", "secret-pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rep, err := e.m.Open(ctx, "r1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)

	co := rep.ClientOptions()
	if co.Username != "starfilesync" {
		t.Errorf("Username = %q, want starfilesync", co.Username)
	}
	if co.Hostname != "node-a" {
		t.Errorf("Hostname = %q, want node-a", co.Hostname)
	}

	got, err := e.st.GetRepo(ctx, "r1")
	if err != nil {
		t.Fatalf("GetRepo: %v", err)
	}
	if !got.Maintainer {
		t.Error("Create must store Maintainer=true")
	}
	if _, err := os.Stat(e.formatBlobPath()); err != nil {
		t.Errorf("format blob missing: %v", err)
	}
}

func TestCreate_EmptyNodeNameUsesStarFileSyncHostname(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rep, err := e.m.Open(ctx, "r1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)
	if h := rep.ClientOptions().Hostname; h != "starfilesync" {
		t.Errorf("Hostname = %q, want starfilesync", h)
	}
}

func TestCreate_WritesDefaultGlobalPolicy(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rep, err := e.m.Open(ctx, "r1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)
	pol, err := getGlobalPolicy(ctx, rep)
	if err != nil {
		t.Fatalf("GetDefinedPolicy: %v", err)
	}
	if pol.CompressionPolicy.CompressorName != "zstd" || pol.CompressionPolicy.MinSize != 4096 {
		t.Errorf("stored compression policy = %+v", pol.CompressionPolicy)
	}
	// 仓库里的有效策略（与 kopia 内置默认值合并后）必须是"永久保留"。
	eff, _, _, err := policy.GetEffectivePolicy(ctx, rep, snapshot.SourceInfo{Host: "n", UserName: "starfilesync", Path: "/data"})
	if err != nil {
		t.Fatalf("GetEffectivePolicy: %v", err)
	}
	assertKeepForever(t, eff.RetentionPolicy)
}

func TestCreate_SetsMaintenanceOwner(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "node-a")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rep, err := e.m.Open(ctx, "r1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)
	has, err := maintenance.HasParams(ctx, rep)
	if err != nil || !has {
		t.Fatalf("HasParams = %v, %v; want true", has, err)
	}
	p, err := maintenance.GetParams(ctx, rep)
	if err != nil {
		t.Fatalf("GetParams: %v", err)
	}
	if p.Owner != "starfilesync@node-a" {
		t.Errorf("maintenance Owner = %q, want starfilesync@node-a", p.Owner)
	}
	if !p.QuickCycle.Enabled || !p.FullCycle.Enabled {
		t.Errorf("maintenance cycles must use kopia defaults (enabled): %+v", p)
	}
}

func TestConnect_DoesNotTakeMaintenanceOwnership(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "node-a")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	e2 := &env{cfg: config.Config{DataDir: t.TempDir(), NodeName: "node-b"}, st: e.st, epRoot: e.epRoot}
	e2.m = New(e2.cfg, e.st)
	if err := e2.m.Connect(ctx, testRepo("r2", "pw")); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	rep, err := e2.m.Open(ctx, "r2")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)
	p, err := maintenance.GetParams(ctx, rep)
	if err != nil {
		t.Fatalf("GetParams: %v", err)
	}
	if p.Owner != "starfilesync@node-a" {
		t.Errorf("Connect changed maintenance Owner to %q", p.Owner)
	}
}

// assertKeepForever 断言保留策略不会删除任何快照。
func assertKeepForever(t *testing.T, r policy.RetentionPolicy) {
	t.Helper()
	if r.KeepLatest == nil || *r.KeepLatest != math.MaxInt32 {
		t.Errorf("KeepLatest = %s, want %d", optStr(r.KeepLatest), math.MaxInt32)
	}
	for name, v := range map[string]*policy.OptionalInt{"KeepHourly": r.KeepHourly, "KeepDaily": r.KeepDaily,
		"KeepWeekly": r.KeepWeekly, "KeepMonthly": r.KeepMonthly, "KeepAnnual": r.KeepAnnual} {
		if v == nil || *v != 0 {
			t.Errorf("%s = %s, want explicit 0", name, optStr(v))
		}
	}
	// 行为验证：300 个快照全部保留。
	base := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var ms []*snapshot.Manifest
	for i := range 300 {
		ms = append(ms, &snapshot.Manifest{StartTime: fs.UTCTimestamp(base.Add(time.Duration(i) * time.Hour).UnixNano())})
	}
	r.ComputeRetentionReasons(ms)
	for i, m := range ms {
		if len(m.RetentionReasons) == 0 {
			t.Fatalf("snapshot %d would be expired", i)
		}
	}
}

func TestCreate_RefusesExistingRepo(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("r1", "pw1")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	before, err := os.Stat(e.formatBlobPath())
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(20 * time.Millisecond) // 让任何重写都能体现在 mtime 上

	err = e.m.Create(ctx, testRepo("r2", "pw2"))
	if !errors.Is(err, ErrRepoExists) {
		t.Fatalf("second Create err = %v, want ErrRepoExists", err)
	}
	after, err := os.Stat(e.formatBlobPath())
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Fatalf("format blob changed: %v/%d -> %v/%d", before.ModTime(), before.Size(), after.ModTime(), after.Size())
	}
	if _, err := e.st.GetRepo(ctx, "r2"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("refused Create must not write store, GetRepo err = %v", err)
	}
	if _, err := os.Stat(e.configFile("r2")); !os.IsNotExist(err) {
		t.Errorf("refused Create must not leave config file, stat err = %v", err)
	}
	// 原仓库仍能用原密码打开
	rep, err := e.m.Open(ctx, "r1")
	if err != nil {
		t.Fatalf("Open original after refused Create: %v", err)
	}
	rep.Close(ctx)
}

func TestCreate_RefusesExistingRepoID(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	r := testRepo("r1", "other")
	r.SubPath = "elsewhere"
	if err := e.m.Create(ctx, r); err == nil {
		t.Fatal("Create with an ID already in store must fail")
	}
	if _, err := os.Stat(filepath.Join(e.epRoot, "elsewhere", "kopia.repository.f")); !os.IsNotExist(err) {
		t.Errorf("must not initialize at new location, stat err = %v", err)
	}
	got, err := e.st.GetRepo(ctx, "r1")
	if err != nil || got.Password != "pw" || got.SubPath != "backup/main" {
		t.Errorf("original store row changed: %+v, %v", got, err)
	}
}

func TestCreate_GeneratesIDWhenEmpty(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	repos, err := e.st.ListRepos(ctx)
	if err != nil || len(repos) != 1 || repos[0].ID == "" {
		t.Fatalf("ListRepos = %+v, %v", repos, err)
	}
	rep, err := e.m.Open(ctx, repos[0].ID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	rep.Close(ctx)
}

func TestCreate_RequiresPassword(t *testing.T) {
	e := newEnv(t, "n")
	if err := e.m.Create(context.Background(), testRepo("r1", "")); err == nil {
		t.Fatal("Create without password must fail")
	}
	if _, err := os.Stat(e.formatBlobPath()); !os.IsNotExist(err) {
		t.Errorf("nothing must be initialized, stat err = %v", err)
	}
}

func TestConnect_WrongPassword(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("r1", "right")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := e.m.Connect(ctx, testRepo("r2", "wrong")); err == nil {
		t.Fatal("Connect with wrong password succeeded")
	}
	if _, err := e.st.GetRepo(ctx, "r2"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("store must not contain r2, GetRepo err = %v", err)
	}
	if _, err := os.Stat(e.configFile("r2")); !os.IsNotExist(err) {
		t.Errorf("config file must not remain, stat err = %v", err)
	}
}

func TestConnect_ExistingRepo(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := e.m.Connect(ctx, testRepo("r2", "pw")); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	got, err := e.st.GetRepo(ctx, "r2")
	if err != nil {
		t.Fatalf("GetRepo: %v", err)
	}
	if got.Maintainer {
		t.Error("Connect must not mark repo as maintainer by default")
	}
	rep, err := e.m.Open(ctx, "r2")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)
	if rep.ClientOptions().Username != "starfilesync" {
		t.Errorf("Username = %q", rep.ClientOptions().Username)
	}
}

func TestConnect_NotInitialized(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	// 目标目录不存在：失败且不创建目录
	if err := e.m.Connect(ctx, testRepo("r1", "pw")); err == nil {
		t.Fatal("Connect to missing target must fail")
	}
	if _, err := os.Stat(filepath.Join(e.epRoot, "backup")); !os.IsNotExist(err) {
		t.Errorf("Connect must not create anything at the target, stat err = %v", err)
	}
	// 目标目录存在但为空：ErrRepositoryNotInitialized，且目录里不写任何东西
	empty := filepath.Join(e.epRoot, "empty")
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	r := testRepo("r1", "pw")
	r.SubPath = "empty"
	if err := e.m.Connect(ctx, r); !errors.Is(err, repo.ErrRepositoryNotInitialized) {
		t.Fatalf("Connect err = %v, want ErrRepositoryNotInitialized", err)
	}
	// kopia sharded 存储（与官方 CLI 相同）在首次访问时会写入缺失的 .shards 参数文件；
	// 除此之外不得写入任何东西，尤其不能出现格式 blob。
	entries, err := os.ReadDir(empty)
	if err != nil {
		t.Fatal(err)
	}
	for _, de := range entries {
		if de.Name() != ".shards" {
			t.Errorf("Connect wrote %q into empty target", de.Name())
		}
	}
	if _, err := os.Stat(e.configFile("r1")); !os.IsNotExist(err) {
		t.Errorf("config file must not remain, stat err = %v", err)
	}
	if _, err := e.st.GetRepo(ctx, "r1"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("store must not contain r1, err = %v", err)
	}
}

func TestCreate_RejectsUnsafeID(t *testing.T) {
	e := newEnv(t, "n")
	for _, id := range []string{"../x", "a/b", "a.b"} {
		if err := e.m.Create(context.Background(), testRepo(id, "pw")); err == nil {
			t.Errorf("Create(%q) must fail", id)
		}
	}
	if _, err := os.Stat(e.formatBlobPath()); !os.IsNotExist(err) {
		t.Errorf("nothing must be initialized, stat err = %v", err)
	}
}

func TestOpen_Unknown(t *testing.T) {
	e := newEnv(t, "n")
	if _, err := e.m.Open(context.Background(), "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Open unknown err = %v, want ErrNotFound", err)
	}
}

func TestDisconnect_KeepsRemoteData(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	remoteBefore := countFiles(t, filepath.Join(e.epRoot, "backup", "main"))
	if err := e.m.Disconnect(ctx, "r1"); err != nil {
		t.Fatalf("Disconnect: %v", err)
	}
	if _, err := os.Stat(e.configFile("r1")); !os.IsNotExist(err) {
		t.Errorf("config file must be removed, stat err = %v", err)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.RepoConfigDir(), "r1.cache")); !os.IsNotExist(err) {
		t.Errorf("cache dir must be removed, stat err = %v", err)
	}
	if _, err := e.st.GetRepo(ctx, "r1"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("store row must be removed, err = %v", err)
	}
	if got := countFiles(t, filepath.Join(e.epRoot, "backup", "main")); got != remoteBefore || got == 0 {
		t.Errorf("remote files %d -> %d", remoteBefore, got)
	}
	// 断开后可以重新连接
	if err := e.m.Connect(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
}

func TestDisconnect_InUseKeepsEverything(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	if err := e.st.PutTask(ctx, store.Task{ID: "t1", Name: "t", TargetRepoIDs: []string{"r1"}}); err != nil {
		t.Fatalf("PutTask: %v", err)
	}
	if err := e.m.Disconnect(ctx, "r1"); !errors.Is(err, store.ErrInUse) {
		t.Fatalf("Disconnect err = %v, want ErrInUse", err)
	}
	if _, err := os.Stat(e.configFile("r1")); err != nil {
		t.Errorf("config file must remain: %v", err)
	}
}

func TestDefaultPolicy(t *testing.T) {
	p := DefaultGlobalPolicy()
	// 与 kopia 内置默认策略合并后（即 kopia CLI 看到的有效策略）仍是永久保留。
	eff, _ := policy.MergePolicies([]*policy.Policy{p, policy.DefaultPolicy}, policy.GlobalPolicySourceInfo)
	assertKeepForever(t, eff.RetentionPolicy)
	if p.ErrorHandlingPolicy.IgnoreFileErrors == nil || !bool(*p.ErrorHandlingPolicy.IgnoreFileErrors) {
		t.Error("IgnoreFileErrors must be true")
	}
	c := p.CompressionPolicy
	if c.CompressorName != "zstd" {
		t.Errorf("CompressorName = %q", c.CompressorName)
	}
	if c.MinSize != 4096 {
		t.Errorf("MinSize = %d", c.MinSize)
	}
	for _, ext := range []string{".zip", ".7z", ".rar", ".gz", ".xz", ".zst", ".bz2", ".jpg", ".jpeg", ".png",
		".webp", ".heic", ".mp4", ".mkv", ".mov", ".avi", ".mp3", ".flac", ".aac", ".ogg", ".pdf", ".docx",
		".xlsx", ".pptx", ".apk", ".iso"} {
		if !slices.Contains(c.NeverCompress, ext) {
			t.Errorf("NeverCompress missing %s", ext)
		}
	}
}

func countFiles(t *testing.T, dir string) int {
	t.Helper()
	n := 0
	err := filepath.WalkDir(dir, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			n++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func getGlobalPolicy(ctx context.Context, rep repo.Repository) (*policy.Policy, error) {
	return policy.GetDefinedPolicy(ctx, rep, policy.GlobalPolicySourceInfo)
}

func optStr(v *policy.OptionalInt) string {
	if v == nil {
		return "nil"
	}
	return strconv.Itoa(int(*v))
}

// setGlobal 用 fn 改写仓库 repoID 的全局策略（fn 返回 nil 表示删除全局策略）。
func setGlobal(t *testing.T, m *Manager, repoID string, p *policy.Policy) {
	t.Helper()
	ctx := context.Background()
	rep, err := m.Open(ctx, repoID)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)
	err = repo.WriteSession(ctx, rep, repo.WriteSessionOptions{Purpose: "test"}, func(ctx context.Context, w repo.RepositoryWriter) error {
		if p == nil {
			return policy.RemovePolicy(ctx, w, policy.GlobalPolicySourceInfo)
		}
		return policy.SetPolicy(ctx, w, policy.GlobalPolicySourceInfo, p)
	})
	if err != nil {
		t.Fatalf("write global policy: %v", err)
	}
}

func TestGlobalRetentionIsForever(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "node-a")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	check := func(m *Manager, id string, want bool) {
		t.Helper()
		got, err := m.GlobalRetentionIsForever(ctx, id)
		if err != nil || got != want {
			t.Fatalf("GlobalRetentionIsForever(%s) = %v, %v; want %v, nil", id, got, err, want)
		}
	}
	check(e.m, "r1", true)

	// kopia CLI 建的仓库：全局策略是 kopia 默认（latest 10 …）。另一节点连接后应能识别。
	setGlobal(t, e.m, "r1", policy.DefaultPolicy)
	e2 := &env{cfg: config.Config{DataDir: t.TempDir(), NodeName: "node-b"}, st: e.st, epRoot: e.epRoot}
	e2.m = New(e2.cfg, e.st)
	if err := e2.m.Connect(ctx, testRepo("r2", "pw")); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	check(e2.m, "r2", false)

	// 没有全局策略：kopia 内置默认保留生效。
	setGlobal(t, e.m, "r1", nil)
	check(e.m, "r1", false)

	// 全部 Keep* 显式为 0：kopia 视为保留全部。
	zero := policy.OptionalInt(0)
	setGlobal(t, e.m, "r1", &policy.Policy{RetentionPolicy: policy.RetentionPolicy{
		KeepLatest: &zero, KeepHourly: &zero, KeepDaily: &zero, KeepWeekly: &zero, KeepMonthly: &zero, KeepAnnual: &zero,
	}})
	check(e.m, "r1", true)
}

func TestSetNodeName_AffectsNewRepos(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "old-name")
	e.m.SetNodeName("new-name")
	if err := e.m.Create(ctx, testRepo("r1", "pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}
	rep, err := e.m.Open(ctx, "r1")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer rep.Close(ctx)
	if h := rep.ClientOptions().Hostname; h != "new-name" {
		t.Errorf("Hostname = %q, want new-name", h)
	}
}
