package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/snapshot/policy"

	"github.com/huanfeng/starfilesync/internal/blobstore"
	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/notify"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/store"
)

// blobstore 只能注册一次 resolver，经 curStore 间接取端点。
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

type testEnv struct {
	t      *testing.T
	srv    *httptest.Server
	client *http.Client
	st     *store.Store
	m      *repomgr.Manager
	clock  *time.Time
	deps   Deps
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg := config.Config{DataDir: t.TempDir(), NodeName: "node"}
	st, err := store.Open(filepath.Join(cfg.DataDir, "starfilesync.db"))
	if err != nil {
		t.Fatal(err)
	}
	curStore.Store(st)
	m := repomgr.New(cfg, st)
	r := runner.New(st, m, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	r.Start(ctx)
	nt := notify.New(st, notify.DefaultSenders(), time.Now)
	deps := Deps{Store: st, Repos: m, Runner: r, Notifier: nt, NodeName: cfg.NodeName, LocalToken: testLocalToken}
	s := New(deps)
	srv := httptest.NewServer(s.Handler())
	jar, _ := cookiejar.New(nil)
	e := &testEnv{t: t, srv: srv, client: &http.Client{Jar: jar}, st: st, m: m, deps: deps}
	t.Cleanup(func() {
		srv.Close()
		cancel()
		r.Wait()
		curStore.Store(nil)
		st.Close()
	})
	return e
}

func (e *testEnv) do(method, path string, body any, hdr ...string) (int, []byte, http.Header) {
	e.t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := e.client.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, b, resp.Header
}

// call 期望 want 状态码，并把 JSON 响应解到 out（可为 nil）。
func (e *testEnv) call(method, path string, body any, want int, out any) {
	e.t.Helper()
	code, b, _ := e.do(method, path, body)
	if code != want {
		e.t.Fatalf("%s %s = %d, want %d: %s", method, path, code, want, b)
	}
	if out != nil {
		if err := json.Unmarshal(b, out); err != nil {
			e.t.Fatalf("decode %s: %v", b, err)
		}
	}
}

func (e *testEnv) setup() {
	e.t.Helper()
	e.call("POST", "/api/setup", map[string]any{"password": "admin-pass-1"}, 200, nil)
}

type idResp struct {
	ID string `json:"id"`
}

func (e *testEnv) localEndpoint() (id, root string) {
	e.t.Helper()
	root = e.t.TempDir()
	var r idResp
	e.call("POST", "/api/endpoints", map[string]any{"name": "local", "kind": "local", "path": root}, 201, &r)
	return r.ID, root
}

func (e *testEnv) repo(epID, sub, pw string) (idResp, int) {
	e.t.Helper()
	code, b, _ := e.do("POST", "/api/repos", map[string]any{
		"name": "r-" + sub, "endpointId": epID, "subPath": sub, "password": pw, "mode": "create"})
	var r idResp
	json.Unmarshal(b, &r)
	return r, code
}

func TestAPI_SetupOnce(t *testing.T) {
	e := newEnv(t)
	var s struct{ NeedsSetup bool }
	e.call("GET", "/api/setup/status", nil, 200, &s)
	if !s.NeedsSetup {
		t.Fatal("needsSetup should be true")
	}
	e.setup()
	e.call("POST", "/api/setup", map[string]any{"password": "another-pass-2"}, 409, nil)
	e.call("GET", "/api/setup/status", nil, 200, &s)
	if s.NeedsSetup {
		t.Fatal("needsSetup should be false")
	}
}

func TestAPI_RequiresLogin(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.call("POST", "/api/logout", nil, 204, nil)
	e.call("GET", "/api/tasks", nil, 401, nil)
	e.call("POST", "/api/login", map[string]any{"password": "wrong"}, 401, nil)
	code, _, hdr := e.do("POST", "/api/login", map[string]any{"password": "admin-pass-1"})
	if code != 200 {
		t.Fatalf("login = %d", code)
	}
	c := hdr.Get("Set-Cookie")
	if !strings.Contains(c, "starfilesync_session=") || !strings.Contains(c, "HttpOnly") || !strings.Contains(c, "SameSite=Strict") {
		t.Fatalf("cookie = %q", c)
	}
	e.call("GET", "/api/tasks", nil, 200, nil)
}

func TestAPI_UnknownFieldAndBigBody(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.call("POST", "/api/endpoints", map[string]any{"name": "x", "kind": "local", "path": "/tmp", "bogus": 1}, 400, nil)
	big := map[string]any{"name": strings.Repeat("a", 2<<20), "kind": "local", "path": "/tmp"}
	e.call("POST", "/api/endpoints", big, 400, nil)
}

func TestAPI_EndpointSecretsNeverReturned(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var created idResp
	req := map[string]any{"name": "dav", "kind": "webdav", "path": "x",
		"params": map[string]string{"url": "http://h/dav", "user": "u"}, "secrets": map[string]string{"pass": "S3cretPw!"}}
	code, b, _ := e.do("POST", "/api/endpoints", req)
	if code != 201 || strings.Contains(string(b), "S3cretPw!") {
		t.Fatalf("create = %d %s", code, b)
	}
	json.Unmarshal(b, &created)
	for _, p := range []string{"/api/endpoints", "/api/endpoints/" + created.ID} {
		code, b, _ := e.do("GET", p, nil)
		if code != 200 || strings.Contains(string(b), "S3cretPw!") || !strings.Contains(string(b), "******") {
			t.Fatalf("GET %s = %d %s", p, code, b)
		}
	}
	// PUT 带 ****** 保留旧密码
	req["name"] = "dav2"
	req["secrets"] = map[string]string{"pass": "******"}
	e.call("PUT", "/api/endpoints/"+created.ID, req, 200, nil)
	got, err := e.st.GetEndpoint(context.Background(), created.ID)
	if err != nil || got.Secrets["pass"] != "S3cretPw!" || got.Name != "dav2" {
		t.Fatalf("stored = %+v %v", got, err)
	}
	e.call("GET", "/api/endpoints/nope", nil, 404, nil)
}

func TestAPI_EndpointDeleteInUse(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	if _, code := e.repo(ep, "r1", "pw"); code != 201 {
		t.Fatalf("repo = %d", code)
	}
	e.call("DELETE", "/api/endpoints/"+ep, nil, 409, nil)
}

func TestAPI_RepoCreateConflict(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	if _, code := e.repo(ep, "same", "pw"); code != 201 {
		t.Fatalf("first = %d", code)
	}
	if _, code := e.repo(ep, "same", "pw"); code != 409 {
		t.Fatalf("second = %d, want 409", code)
	}
	// 同一位置已登记时 connect 也被拒绝；断开登记后可重新连接已有仓库
	e.call("POST", "/api/repos", map[string]any{"name": "again", "endpointId": ep, "subPath": "same", "password": "pw", "mode": "connect"}, 409, nil)
	var rl []struct {
		ID string `json:"id"`
	}
	e.call("GET", "/api/repos", nil, 200, &rl)
	e.call("DELETE", "/api/repos/"+rl[0].ID, nil, 204, nil)
	e.call("POST", "/api/repos", map[string]any{"name": "again", "endpointId": ep, "subPath": "same", "password": "pw", "mode": "connect"}, 201, nil)
	// 密码不会出现在列表里
	code, b, _ := e.do("GET", "/api/repos", nil)
	if code != 200 || strings.Contains(string(b), `"pw"`) || strings.Contains(strings.ToLower(string(b)), "password") {
		t.Fatalf("repos list = %d %s", code, b)
	}
	e.call("POST", "/api/repos", map[string]any{"name": "x", "endpointId": "nope", "password": "pw", "mode": "create"}, 400, nil)
	e.call("POST", "/api/repos", map[string]any{"name": "x", "endpointId": ep, "password": "pw", "mode": "weird"}, 400, nil)
}

// 全局保留策略不是永久保留的仓库（如 kopia CLI 建的）在列表里带 retentionWarning。
func TestAPI_RepoRetentionWarning(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	r1, code := e.repo(ep, "w", "pw")
	if code != 201 {
		t.Fatalf("create = %d", code)
	}
	type repoItem struct {
		ID               string `json:"id"`
		RetentionWarning bool   `json:"retentionWarning"`
	}
	warnings := func() map[string]bool {
		var list []repoItem
		e.call("GET", "/api/repos", nil, 200, &list)
		out := map[string]bool{}
		for _, x := range list {
			out[x.ID] = x.RetentionWarning
		}
		return out
	}
	if w := warnings(); w[r1.ID] {
		t.Fatalf("starfilesync-created repo must not warn: %v", w)
	}

	ctx := context.Background()
	rep, err := e.m.Open(ctx, r1.ID)
	if err != nil {
		t.Fatal(err)
	}
	err = repo.WriteSession(ctx, rep, repo.WriteSessionOptions{Purpose: "test"}, func(ctx context.Context, w repo.RepositoryWriter) error {
		return policy.SetPolicy(ctx, w, policy.GlobalPolicySourceInfo, policy.DefaultPolicy)
	})
	rep.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	// 同一位置只能登记一个库：先断开 r1（不删远端数据）再用 connect 连入
	e.call("DELETE", "/api/repos/"+r1.ID, nil, 204, nil)
	var r2 repoItem
	e.call("POST", "/api/repos", map[string]any{"name": "cli", "endpointId": ep, "subPath": "w", "password": "pw", "mode": "connect"}, 201, &r2)
	if !r2.RetentionWarning {
		t.Errorf("connect response: retentionWarning = false, want true")
	}
	if w := warnings(); !w[r2.ID] {
		t.Errorf("list: retentionWarning for connected repo = false, want true: %v", w)
	}
}

// hangEnv 建立 n 个仓库，再把它们的端点换成永不应答的 webdav 服务，并返回新 Server（缓存为空）的环境。
// hits 统计该服务收到的请求数。
func hangEnv(t *testing.T, n int) (e *testEnv, ep string, hits *atomic.Int64) {
	t.Helper()
	e = newEnv(t)
	e.setup()
	var eps []string
	for i := 0; i < n; i++ {
		id, _ := e.localEndpoint()
		r, code := e.repo(id, "a", "pw")
		if code != 201 || r.ID == "" {
			t.Fatalf("create = %d", code)
		}
		eps = append(eps, id)
	}
	hits = new(atomic.Int64)
	done := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { hits.Add(1); <-done }))
	t.Cleanup(func() { close(done); hang.Close() })
	for _, id := range eps { // 直接写 store，绕过 API 的位置修改限制
		if err := e.st.PutEndpoint(context.Background(), endpoint.Endpoint{ID: id, Name: "dead", Kind: endpoint.KindWebDAV,
			Path: "x", Params: map[string]string{"url": hang.URL, "user": "u"}, Secrets: map[string]string{"pass": "p"}}); err != nil {
			t.Fatal(err)
		}
	}
	srv2 := httptest.NewServer(New(e.deps).Handler()) // 新 Server：丢弃创建仓库时填充的缓存
	t.Cleanup(srv2.Close)
	e.srv = srv2
	e.call("POST", "/api/login", map[string]any{"password": "admin-pass-1"}, 200, nil)
	return e, eps[0], hits
}

func (e *testEnv) listReposTimed(n int) time.Duration {
	e.t.Helper()
	start := time.Now()
	var list []map[string]any
	e.call("GET", "/api/repos", nil, 200, &list)
	if len(list) != n {
		e.t.Fatalf("list = %d repos, want %d", len(list), n)
	}
	return time.Since(start)
}

// 远端不可达（连接可建立但永不应答）时，仓库列表不能被 retentionWarning 拖住；多个仓库并行检查。
func TestAPI_RepoListUnreachableFast(t *testing.T) {
	e, _, _ := hangEnv(t, 2)
	for i := 0; i < 2; i++ { // 第二次应命中失败缓存，同样要快
		if d := e.listReposTimed(2); d > 5*time.Second {
			t.Fatalf("GET /api/repos took %v, want < 5s", d)
		}
	}
}

// 失败缓存在端点变更后失效：下一次列出重新检查。
func TestAPI_RetentionFailureClearedOnEndpointUpdate(t *testing.T) {
	e, ep, hits := hangEnv(t, 1)
	e.listReposTimed(1)
	before := hits.Load()
	if before == 0 {
		t.Fatal("expected the unreachable server to be hit")
	}
	e.listReposTimed(1)
	if hits.Load() != before {
		t.Fatalf("second list should hit the failure cache, hits %d -> %d", before, hits.Load())
	}
	var cur map[string]any
	e.call("GET", "/api/endpoints/"+ep, nil, 200, &cur)
	cur["name"] = "renamed"
	delete(cur, "id")
	e.call("PUT", "/api/endpoints/"+ep, cur, 200, nil)
	e.listReposTimed(1)
	if hits.Load() == before {
		t.Fatal("list after endpoint update should re-check the repo")
	}
}

// 同一仓库同时只有一个检查在途：并发两次列出不会比一次多打远端。
func TestAPI_RetentionCheckSingleFlight(t *testing.T) {
	e, _, hits := hangEnv(t, 1)
	var wg sync.WaitGroup
	for i := 0; i < 3; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); e.listReposTimed(1) }()
	}
	wg.Wait()
	perCheck := hits.Load()
	e2, _, hits2 := hangEnv(t, 1)
	e2.listReposTimed(1)
	if perCheck > hits2.Load() {
		t.Fatalf("concurrent lists hit remote %d times, single list %d", perCheck, hits2.Load())
	}
}

type testStatus struct {
	TaskID     string `json:"taskId"`
	Running    bool   `json:"running"`
	LastStatus string `json:"lastStatus"`
}

func (e *testEnv) runTask(taskID string) {
	e.t.Helper()
	e.call("POST", "/api/tasks/"+taskID+"/run", nil, 202, nil)
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		var ss []testStatus
		e.call("GET", "/api/status", nil, 200, &ss)
		for _, s := range ss {
			if s.TaskID == taskID && !s.Running && s.LastStatus != "" {
				if s.LastStatus != "success" {
					e.t.Fatalf("last status = %q", s.LastStatus)
				}
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.t.Fatal("task did not finish")
}

type flow struct {
	e          *testEnv
	ep, root   string
	repoID     string
	taskID     string
	src        string
	snapID     string
	repoPass   string
	epSecretIn string
}

func newFlow(t *testing.T) *flow {
	e := newEnv(t)
	e.setup()
	f := &flow{e: e, repoPass: "Repo-Pass-XYZ"}
	f.ep, f.root = e.localEndpoint()
	r, code := e.repo(f.ep, "main", f.repoPass)
	if code != 201 {
		t.Fatalf("repo = %d", code)
	}
	f.repoID = r.ID
	f.src = t.TempDir()
	os.MkdirAll(filepath.Join(f.src, "sub"), 0o755)
	os.WriteFile(filepath.Join(f.src, "hello.txt"), []byte("hello world 0123456789"), 0o644)
	os.WriteFile(filepath.Join(f.src, "sub", "a.txt"), []byte("aaa"), 0o644)
	var tk idResp
	e.call("POST", "/api/tasks", map[string]any{
		"name": "t1", "sourcePath": f.src, "targetRepoIds": []string{f.repoID},
		"schedule": map[string]any{"kind": "manual"}, "excludes": []string{}, "enabled": true}, 201, &tk)
	f.taskID = tk.ID
	e.runTask(f.taskID)
	var snaps []struct {
		ID    string `json:"id"`
		Files int64  `json:"files"`
	}
	e.call("GET", "/api/repos/"+f.repoID+"/snapshots?source="+url.QueryEscape(f.src), nil, 200, &snaps)
	if len(snaps) != 1 {
		t.Fatalf("snapshots = %+v", snaps)
	}
	f.snapID = snaps[0].ID
	return f
}

func TestAPI_FullBackupFlow(t *testing.T) {
	f := newFlow(t)
	e := f.e
	base := "/api/repos/" + f.repoID + "/snapshots/" + f.snapID
	var ls struct {
		Entries []struct {
			Name string `json:"name"`
			Dir  bool   `json:"dir"`
			Size int64  `json:"size"`
		} `json:"entries"`
		Total int `json:"total"`
	}
	e.call("GET", base+"/ls?path=", nil, 200, &ls)
	if ls.Total != 2 || ls.Entries[0].Name != "sub" || !ls.Entries[0].Dir || ls.Entries[1].Name != "hello.txt" {
		t.Fatalf("ls = %+v", ls)
	}
	code, b, hdr := e.do("GET", base+"/file?path=hello.txt", nil)
	if code != 200 || string(b) != "hello world 0123456789" || !strings.HasPrefix(hdr.Get("Content-Disposition"), "attachment") {
		t.Fatalf("file = %d %q %v", code, b, hdr)
	}
	e.call("GET", base+"/ls?path=hello.txt", nil, 400, nil)
	e.call("GET", base+"/file?path=sub", nil, 400, nil)
	e.call("GET", base+"/file?path=missing", nil, 404, nil)
	e.call("GET", base+"/ls?path=../x", nil, 400, nil)
	e.call("GET", "/api/repos/nope/snapshots", nil, 404, nil)

	// zip
	code, b, hdr = e.do("GET", base+"/zip?path=sub", nil)
	if code != 200 || hdr.Get("Content-Type") != "application/zip" || len(b) < 4 || string(b[:2]) != "PK" {
		t.Fatalf("zip = %d %v", code, hdr)
	}

	// restore
	dest := filepath.Join(t.TempDir(), "out")
	e.call("POST", base+"/restore", map[string]any{"path": "sub", "destDir": dest, "overwrite": false}, 200, nil)
	if got, _ := os.ReadFile(filepath.Join(dest, "a.txt")); string(got) != "aaa" {
		t.Fatalf("restored = %q", got)
	}
	e.call("POST", base+"/restore", map[string]any{"path": "sub", "destDir": "relative"}, 400, nil)

	// runs
	var runs []struct {
		TaskID string `json:"taskId"`
		Status string `json:"status"`
	}
	e.call("GET", "/api/runs?task="+f.taskID+"&limit=10", nil, 200, &runs)
	if len(runs) != 1 || runs[0].Status != "success" {
		t.Fatalf("runs = %+v", runs)
	}

	// 按任务筛选快照（服务端用 TaskSourceKey 解析源）
	var snaps []struct {
		ID string `json:"id"`
	}
	e.call("GET", "/api/repos/"+f.repoID+"/snapshots?task="+f.taskID, nil, 200, &snaps)
	if len(snaps) != 1 || snaps[0].ID != f.snapID {
		t.Fatalf("snapshots by task = %+v", snaps)
	}
	e.call("GET", "/api/repos/"+f.repoID+"/snapshots?task=nope", nil, 400, nil)
}

func TestAPI_FileRange(t *testing.T) {
	f := newFlow(t)
	path := "/api/repos/" + f.repoID + "/snapshots/" + f.snapID + "/file?path=hello.txt"
	code, b, hdr := f.e.do("GET", path, nil, "Range", "bytes=0-3")
	if code != 206 || string(b) != "hell" || hdr.Get("Content-Range") != "bytes 0-3/22" {
		t.Fatalf("range = %d %q %v", code, b, hdr)
	}
}

func TestAPI_RecoveryInfo(t *testing.T) {
	f := newFlow(t)
	code, b, hdr := f.e.do("GET", "/api/repos/"+f.repoID+"/recovery", nil)
	s := string(b)
	if code != 200 || !strings.HasPrefix(hdr.Get("Content-Type"), "text/plain") {
		t.Fatalf("recovery = %d %v", code, hdr)
	}
	want := "kopia repo connect filesystem --path " + filepath.Join(f.root, "main")
	if !strings.Contains(s, want) || !strings.Contains(s, "<PASSWORD>") || strings.Contains(s, f.repoPass) {
		t.Fatalf("recovery text:\n%s", s)
	}
}

func TestAPI_RecoveryInfoRemoteKinds(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ctx := context.Background()
	put := func(ep endpoint.Endpoint, sub string) string {
		if err := e.st.PutEndpoint(ctx, ep); err != nil {
			t.Fatal(err)
		}
		rid := "r-" + ep.ID
		if err := e.st.PutRepo(ctx, store.Repo{ID: rid, Name: "n-" + ep.ID, EndpointID: ep.ID, SubPath: sub, Password: "RepoPwSecret"}); err != nil {
			t.Fatal(err)
		}
		code, b, _ := e.do("GET", "/api/repos/"+rid+"/recovery", nil)
		if code != 200 {
			t.Fatalf("%s = %d %s", ep.ID, code, b)
		}
		for _, bad := range []string{"RepoPwSecret", "AKIASECRET", "SKSECRET", "DavPwSecret", "SmbPwSecret"} {
			if strings.Contains(string(b), bad) {
				t.Fatalf("%s leaks %s:\n%s", ep.ID, bad, b)
			}
		}
		return string(b)
	}
	s3 := put(endpoint.Endpoint{ID: "s3", Name: "s3", Kind: endpoint.KindS3, Path: "bkt/pre",
		Params:  map[string]string{"endpoint": "http://minio:9000", "region": "us-east-1"},
		Secrets: map[string]string{"access_key_id": "AKIASECRET", "secret_access_key": "SKSECRET"}}, "main")
	for _, w := range []string{"kopia repo connect s3", "--bucket bkt", "--prefix pre/main/", "--endpoint minio:9000", "--disable-tls", "--region us-east-1", "<ACCESS_KEY>", "<SECRET_KEY>"} {
		if !strings.Contains(s3, w) {
			t.Errorf("s3 missing %q:\n%s", w, s3)
		}
	}
	dav := put(endpoint.Endpoint{ID: "dav", Name: "dav", Kind: endpoint.KindWebDAV, Path: "base",
		Params:  map[string]string{"url": "https://h/dav/", "user": "bob"},
		Secrets: map[string]string{"pass": "DavPwSecret"}}, "sub")
	for _, w := range []string{"kopia repo connect webdav", "--url https://h/dav/base/sub", "--webdav-username bob", "<WEBDAV_PASSWORD>"} {
		if !strings.Contains(dav, w) {
			t.Errorf("webdav missing %q:\n%s", w, dav)
		}
	}
	smb := put(endpoint.Endpoint{ID: "smb", Name: "smb", Kind: endpoint.KindSMB, Path: "share/dir",
		Params:  map[string]string{"host": "nas", "user": "bob"},
		Secrets: map[string]string{"pass": "SmbPwSecret"}}, "sub")
	sftp := put(endpoint.Endpoint{ID: "sftp", Name: "sftp", Kind: endpoint.KindSFTP, Path: "srv/bk",
		Params:  map[string]string{"host": "nas", "user": "bob"},
		Secrets: map[string]string{"pass": "SmbPwSecret"}}, "sub")
	for _, w := range []string{"kopia repo connect sftp", "--host nas --port 22 --username bob --path /srv/bk/sub", "<SFTP_PASSWORD>"} {
		if !strings.Contains(sftp, w) {
			t.Errorf("sftp missing %q:\n%s", w, sftp)
		}
	}
	for _, w := range []string{"//nas/share", "kopia repo connect filesystem --path"} {
		if !strings.Contains(smb, w) {
			t.Errorf("smb missing %q:\n%s", w, smb)
		}
	}
}

func TestAPI_LoginConcurrentAttemptsCapped(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.call("POST", "/api/logout", nil, 204, nil)
	const n = 20
	codes := make(chan int, n)
	for i := 0; i < n; i++ {
		go func() {
			code, _, _ := e.do("POST", "/api/login", map[string]any{"password": "bad"})
			codes <- code
		}()
	}
	var c401, c429 int
	for i := 0; i < n; i++ {
		switch c := <-codes; c {
		case 401:
			c401++
		case 429:
			c429++
		default:
			t.Fatalf("unexpected status %d", c)
		}
	}
	if c401 > maxFailures || c401+c429 != n {
		t.Fatalf("401=%d 429=%d, want at most %d 401", c401, c429, maxFailures)
	}
}

func TestAPI_RecoveryStripsUserinfo(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ctx := context.Background()
	e.st.PutEndpoint(ctx, endpoint.Endpoint{ID: "dav", Name: "dav", Kind: endpoint.KindWebDAV, Path: "b",
		Params: map[string]string{"url": "https://user:UserinfoPw@host/dav", "user": "u"}})
	e.st.PutEndpoint(ctx, endpoint.Endpoint{ID: "s3a", Name: "s3a", Kind: endpoint.KindS3, Path: "bkt",
		Params: map[string]string{"endpoint": "https://ak:UserinfoPw@minio:9000"}})
	e.st.PutEndpoint(ctx, endpoint.Endpoint{ID: "s3b", Name: "s3b", Kind: endpoint.KindS3, Path: "bkt",
		Params: map[string]string{"endpoint": "ak:UserinfoPw@minio:9000"}})
	for _, ep := range []string{"dav", "s3a", "s3b"} {
		e.st.PutRepo(ctx, store.Repo{ID: "r" + ep, Name: ep, EndpointID: ep, Password: "x"})
		code, b, _ := e.do("GET", "/api/repos/r"+ep+"/recovery", nil)
		if code != 200 || strings.Contains(string(b), "UserinfoPw") {
			t.Fatalf("%s = %d:\n%s", ep, code, b)
		}
		if ep == "dav" && !strings.Contains(string(b), "--url https://host/dav/b") {
			t.Fatalf("dav url wrong:\n%s", b)
		}
	}
}

func TestAPI_LoginBruteForceDelay(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.call("POST", "/api/logout", nil, 204, nil)
	for i := 0; i < 5; i++ {
		e.call("POST", "/api/login", map[string]any{"password": "bad"}, 401, nil)
	}
	e.call("POST", "/api/login", map[string]any{"password": "bad"}, 429, nil)
	// 锁定期间正确密码也被拒绝
	e.call("POST", "/api/login", map[string]any{"password": "admin-pass-1"}, 429, nil)
}

func TestAPI_TaskValidationAndConflict(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	r1, _ := e.repo(ep, "a", "pw")
	r2, _ := e.repo(ep, "b", "pw")
	src := t.TempDir()
	task := func(name, srcPath string, targets []string, sched map[string]any) map[string]any {
		return map[string]any{"name": name, "sourcePath": srcPath, "targetRepoIds": targets, "schedule": sched, "enabled": true}
	}
	manual := map[string]any{"kind": "manual"}
	var t1 idResp
	e.call("POST", "/api/tasks", task("t1", src, []string{r1.ID}, manual), 201, &t1)
	// 400 cases
	e.call("POST", "/api/tasks", task("x", "relative/p", []string{r1.ID}, manual), 400, nil)
	e.call("POST", "/api/tasks", task("x", t.TempDir(), nil, manual), 400, nil)
	e.call("POST", "/api/tasks", task("x", t.TempDir(), []string{"nope"}, manual), 400, nil)
	e.call("POST", "/api/tasks", task("x", t.TempDir(), []string{r1.ID}, map[string]any{"kind": "interval", "hours": 0}), 400, nil)
	// 409: 同源 + 共享目标仓库（路径经 Clean 比较）
	e.call("POST", "/api/tasks", task("dup", src+"/", []string{r1.ID, r2.ID}, manual), 409, nil)
	// 同源但目标不重叠 -> 允许
	var t2 idResp
	e.call("POST", "/api/tasks", task("ok", src, []string{r2.ID}, manual), 201, &t2)
	// PUT 自身不冲突；改到冲突目标则 409
	e.call("PUT", "/api/tasks/"+t1.ID, task("t1b", src, []string{r1.ID}, manual), 200, nil)
	e.call("PUT", "/api/tasks/"+t1.ID, task("t1b", src, []string{r1.ID, r2.ID}, manual), 409, nil)
	e.call("PUT", "/api/tasks/nope", task("t", src, []string{r1.ID}, manual), 404, nil)
	var got struct {
		Name          string   `json:"name"`
		TargetRepoIDs []string `json:"targetRepoIds"`
	}
	e.call("GET", "/api/tasks/"+t1.ID, nil, 200, &got)
	if got.Name != "t1b" || len(got.TargetRepoIDs) != 1 {
		t.Fatalf("task = %+v", got)
	}
	// 仓库被任务引用时不能断开
	e.call("DELETE", "/api/repos/"+r1.ID, nil, 409, nil)
	e.call("DELETE", "/api/tasks/"+t1.ID, nil, 204, nil)
	e.call("DELETE", "/api/repos/"+r1.ID, nil, 204, nil)
	e.call("DELETE", "/api/tasks/"+t1.ID, nil, 404, nil)
}

type testTask struct {
	ID               string   `json:"id"`
	Name             string   `json:"name"`
	Mode             string   `json:"mode"`
	SourceEndpointID string   `json:"sourceEndpointId"`
	SourcePath       string   `json:"sourcePath"`
	TargetRepoIDs    []string `json:"targetRepoIds"`
	MirrorTargets    []struct {
		EndpointID string `json:"endpointId"`
		SubPath    string `json:"subPath"`
	} `json:"mirrorTargets"`
	Mirror struct {
		DeleteMinFiles int     `json:"deleteMinFiles"`
		DeleteRatio    float64 `json:"deleteRatio"`
		ChangeRatio    float64 `json:"changeRatio"`
		TrashDays      int     `json:"trashDays"`
	} `json:"mirror"`
	Watch bool `json:"watch"`
}

func mirrorTask(name, src string, targets ...map[string]any) map[string]any {
	return map[string]any{"name": name, "mode": "mirror", "sourcePath": src, "mirrorTargets": targets,
		"schedule": map[string]any{"kind": "manual"}, "enabled": true}
}

func mt(ep, sub string) map[string]any { return map[string]any{"endpointId": ep, "subPath": sub} }

func TestAPI_MirrorTaskRoundTrip(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	src := t.TempDir()
	req := mirrorTask("m1", src, mt(ep, "/a/../mirror/"))
	req["mirror"] = map[string]any{"deleteMinFiles": 10, "deleteRatio": 0.5, "changeRatio": 0.6, "trashDays": 7}
	req["watch"] = true
	var created testTask
	e.call("POST", "/api/tasks", req, 201, &created)
	var got testTask
	e.call("GET", "/api/tasks/"+created.ID, nil, 200, &got)
	if got.Mode != "mirror" || got.SourcePath != src || got.SourceEndpointID != "" || !got.Watch ||
		len(got.MirrorTargets) != 1 || got.MirrorTargets[0].EndpointID != ep || got.MirrorTargets[0].SubPath != "mirror" ||
		got.Mirror.DeleteMinFiles != 10 || got.Mirror.DeleteRatio != 0.5 || got.Mirror.ChangeRatio != 0.6 || got.Mirror.TrashDays != 7 ||
		got.TargetRepoIDs == nil || len(got.TargetRepoIDs) != 0 {
		t.Fatalf("task = %+v", got)
	}
	// 未给 mirror 选项时返回默认值
	var t2 testTask
	e.call("POST", "/api/tasks", mirrorTask("m2", t.TempDir(), mt(ep, "other")), 201, &t2)
	if t2.Mirror.DeleteMinFiles != 50 || t2.Mirror.DeleteRatio != 0.1 || t2.Mirror.ChangeRatio != 0.3 || t2.Mirror.TrashDays != 0 {
		t.Fatalf("defaults = %+v", t2.Mirror)
	}
	// 旧客户端不带 mode：按 backup 处理
	r1, _ := e.repo(ep, "repo", "pw")
	var b testTask
	e.call("POST", "/api/tasks", map[string]any{"name": "b", "sourcePath": t.TempDir(), "targetRepoIds": []string{r1.ID},
		"schedule": map[string]any{"kind": "manual"}, "enabled": true}, 201, &b)
	if b.Mode != "backup" || b.MirrorTargets == nil || len(b.MirrorTargets) != 0 {
		t.Fatalf("backup = %+v", b)
	}
	// 校验
	bad := func(m map[string]any) { e.t.Helper(); e.call("POST", "/api/tasks", m, 400, nil) }
	bad(mirrorTask("x", t.TempDir()))                                 // 无目标
	bad(mirrorTask("x", t.TempDir(), mt("nope", "a")))                // 端点不存在
	bad(mirrorTask("x", t.TempDir(), mt(ep, "d"), mt(ep, "/d/")))     // 重复目标
	bad(mirrorTask("x", t.TempDir(), mt(ep, "d1"), mt(ep, "d1/sub"))) // 任务内目标互相包含
	bad(mirrorTask("x", t.TempDir(), mt(ep, "repo/inner")))           // 落在仓库目录里
	bad(mirrorTask("x", t.TempDir(), mt(ep, "")))                     // 包含仓库目录
	withRepos := mirrorTask("x", t.TempDir(), mt(ep, "z"))
	withRepos["targetRepoIds"] = []string{r1.ID}
	bad(withRepos)
	for _, o := range []map[string]any{{"deleteMinFiles": -1}, {"deleteRatio": 1.5}, {"deleteRatio": -0.1}, {"changeRatio": 1.5}, {"changeRatio": -0.1}, {"trashDays": 4000}} {
		m := mirrorTask("x", t.TempDir(), mt(ep, "z"))
		m["mirror"] = o
		bad(m)
	}
	bb := map[string]any{"name": "b2", "mode": "backup", "sourcePath": t.TempDir(), "targetRepoIds": []string{r1.ID},
		"mirrorTargets": []map[string]any{mt(ep, "q")}, "schedule": map[string]any{"kind": "manual"}}
	bad(bb)
	bm := mirrorTask("x", t.TempDir(), mt(ep, "z"))
	bm["mode"] = "weird"
	bad(bm)
}

func TestAPI_MirrorOverlapRejected(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, root := e.localEndpoint()
	// 源在目标里面
	os.MkdirAll(filepath.Join(root, "dst", "src"), 0o755)
	e.call("POST", "/api/tasks", mirrorTask("x", filepath.Join(root, "dst", "src"), mt(ep, "dst")), 400, nil)
	// 目标在源里面
	e.call("POST", "/api/tasks", mirrorTask("x", root, mt(ep, "dst")), 400, nil)
	// 相同
	e.call("POST", "/api/tasks", mirrorTask("x", filepath.Join(root, "dst"), mt(ep, "dst")), 400, nil)
	// 前缀相同但不包含：允许
	e.call("POST", "/api/tasks", mirrorTask("ok", filepath.Join(root, "dst2"), mt(ep, "dst")), 201, nil)
	// 远端源（端点 + 子路径）与同端点目标重叠
	ep2, _ := e.localEndpoint()
	rs := mirrorTask("x", "/data/", mt(ep2, "data/x"))
	rs["sourceEndpointId"] = ep2
	e.call("POST", "/api/tasks", rs, 400, nil)
	rs["mirrorTargets"] = []map[string]any{mt(ep2, "other")}
	var got testTask
	e.call("POST", "/api/tasks", rs, 201, &got)
	if got.SourcePath != "data" || got.SourceEndpointID != ep2 {
		t.Fatalf("remote source = %+v", got)
	}
}

func TestAPI_MirrorTargetConflict(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	var t1 testTask
	e.call("POST", "/api/tasks", mirrorTask("m1", t.TempDir(), mt(ep, "shared")), 201, &t1)
	e.call("POST", "/api/tasks", mirrorTask("m2", t.TempDir(), mt(ep, "shared/")), 409, nil)
	e.call("POST", "/api/tasks", mirrorTask("m2", t.TempDir(), mt(ep, "shared/inner")), 409, nil)
	e.call("POST", "/api/tasks", mirrorTask("m2", t.TempDir(), mt(ep, "")), 409, nil)
	// 更新自身不冲突
	e.call("PUT", "/api/tasks/"+t1.ID, mirrorTask("m1b", t.TempDir(), mt(ep, "shared")), 200, nil)
	e.call("POST", "/api/tasks", mirrorTask("m3", t.TempDir(), mt(ep, "elsewhere")), 201, nil)
}

func TestAPI_WatchRemoteRejected(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	ep2, _ := e.localEndpoint()
	r1, _ := e.repo(ep2, "r", "pw")
	m := map[string]any{"name": "w", "sourceEndpointId": ep, "sourcePath": "data", "targetRepoIds": []string{r1.ID},
		"schedule": map[string]any{"kind": "manual"}, "watch": true}
	e.call("POST", "/api/tasks", m, 400, nil)
	m["watch"] = false
	var got testTask
	e.call("POST", "/api/tasks", m, 201, &got)
	if got.SourceEndpointID != ep || got.SourcePath != "data" {
		t.Fatalf("task = %+v", got)
	}
	// 远端源端点不存在
	m["sourceEndpointId"] = "nope"
	e.call("POST", "/api/tasks", m, 400, nil)
	// R11：远端源同源（SourceKey 相同）且共享仓库 → 409
	m["sourceEndpointId"] = ep
	m["sourcePath"] = "/data/"
	e.call("POST", "/api/tasks", m, 409, nil)
}

func TestAPI_ConfirmTriggers(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, root := e.localEndpoint()
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "f.txt"), []byte("mirror me"), 0o644)
	var tk testTask
	e.call("POST", "/api/tasks", mirrorTask("m", src, mt(ep, "out")), 201, &tk)
	e.call("POST", "/api/tasks/nope/confirm", nil, 404, nil)
	// 没有被拦的运行时确认 → 409
	var errBody struct {
		Error string `json:"error"`
	}
	e.call("POST", "/api/tasks/"+tk.ID+"/confirm", nil, 409, &errBody)
	if errBody.Error != "任务当前没有待确认的操作" {
		t.Fatalf("409 body = %q", errBody.Error)
	}
	// 目标里有 60 个多余文件：计划删除 60 > 50 且 > 10%，运行被拦下
	for i := 0; i < 60; i++ {
		os.MkdirAll(filepath.Join(root, "out"), 0o755)
		os.WriteFile(filepath.Join(root, "out", fmt.Sprintf("stale%02d.txt", i)), []byte("x"), 0o644)
	}
	e.call("POST", "/api/tasks/"+tk.ID+"/run", nil, 202, nil)
	waitBlocked := time.Now().Add(60 * time.Second)
	for {
		var ss []struct {
			TaskID  string `json:"taskId"`
			Blocked bool   `json:"blocked"`
		}
		e.call("GET", "/api/status", nil, 200, &ss)
		blocked := false
		for _, s := range ss {
			blocked = blocked || (s.TaskID == tk.ID && s.Blocked)
		}
		if blocked {
			break
		}
		if time.Now().After(waitBlocked) {
			t.Fatal("task was not blocked")
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.call("POST", "/api/tasks/"+tk.ID+"/confirm", nil, 202, nil)
	deadline := time.Now().Add(60 * time.Second)
	for {
		var ss []struct {
			TaskID         string  `json:"taskId"`
			Running        bool    `json:"running"`
			LastStatus     string  `json:"lastStatus"`
			Blocked        *bool   `json:"blocked"`
			BlockedMessage *string `json:"blockedMessage"`
			WatchDegraded  *bool   `json:"watchDegraded"`
		}
		code, b, _ := e.do("GET", "/api/status", nil)
		if code != 200 || !strings.Contains(string(b), `"mirrorProgress"`) {
			t.Fatalf("status = %d %s", code, b)
		}
		json.Unmarshal(b, &ss)
		done := false
		for _, s := range ss {
			if s.Blocked == nil || s.BlockedMessage == nil || s.WatchDegraded == nil {
				t.Fatalf("status fields missing: %s", b)
			}
			if s.TaskID == tk.ID && !s.Running && s.LastStatus == "success" {
				done = true
			} else if s.TaskID == tk.ID && s.LastStatus == "failed" {
				t.Fatalf("status = %s", b)
			}
		}
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("confirm did not run the task")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if got, _ := os.ReadFile(filepath.Join(root, "out", "f.txt")); string(got) != "mirror me" {
		t.Fatalf("mirrored = %q", got)
	}
	var runs []struct {
		TargetKind string `json:"targetKind"`
		RepoID     string `json:"repoId"`
		Status     string `json:"status"`
	}
	e.call("GET", "/api/runs?task="+tk.ID, nil, 200, &runs)
	if len(runs) != 2 || runs[0].TargetKind != "endpoint" || runs[0].RepoID != ep ||
		runs[0].Status != "success" || runs[1].Status != "blocked" {
		t.Fatalf("runs = %+v", runs)
	}
}

// 任务被修改后，旧的拦截状态清除，确认返回 409。
func TestAPI_UpdateClearsBlocked(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, root := e.localEndpoint()
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "f.txt"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(root, "out"), 0o755)
	for i := 0; i < 60; i++ {
		os.WriteFile(filepath.Join(root, "out", fmt.Sprintf("stale%02d.txt", i)), []byte("x"), 0o644)
	}
	var tk testTask
	e.call("POST", "/api/tasks", mirrorTask("m", src, mt(ep, "out")), 201, &tk)
	e.call("POST", "/api/tasks/"+tk.ID+"/run", nil, 202, nil)
	blocked := func() bool {
		var ss []struct {
			TaskID  string `json:"taskId"`
			Blocked bool   `json:"blocked"`
		}
		e.call("GET", "/api/status", nil, 200, &ss)
		for _, s := range ss {
			if s.TaskID == tk.ID {
				return s.Blocked
			}
		}
		return false
	}
	deadline := time.Now().Add(60 * time.Second)
	for !blocked() {
		if time.Now().After(deadline) {
			t.Fatal("task was not blocked")
		}
		time.Sleep(50 * time.Millisecond)
	}
	e.call("PUT", "/api/tasks/"+tk.ID, mirrorTask("m-renamed", src, mt(ep, "out")), 200, nil)
	if blocked() {
		t.Fatal("blocked should be cleared after update")
	}
	e.call("POST", "/api/tasks/"+tk.ID+"/confirm", nil, 409, nil)
}

// I2：镜像目标不能等于或包含其它任务的源（双向检查）；目标在其它任务源之内仍允许。
func TestAPI_MirrorTargetCannotCoverOtherSources(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, root := e.localEndpoint()
	backupSrc := filepath.Join(root, "data", "docs")
	os.MkdirAll(backupSrc, 0o755)

	// 方向 1：先有源任务（镜像任务 A，源 root/data/docs），新建镜像任务的目标 == 或包含它 → 400
	e.call("POST", "/api/tasks", mirrorTask("a", backupSrc, mt(ep, "elsewhere")), 201, nil)
	e.call("POST", "/api/tasks", mirrorTask("b", t.TempDir(), mt(ep, "data/docs")), 400, nil)
	e.call("POST", "/api/tasks", mirrorTask("b", t.TempDir(), mt(ep, "data")), 400, nil)
	// 目标在其它任务的源之内（串联用法）允许
	e.call("POST", "/api/tasks", mirrorTask("c", t.TempDir(), mt(ep, "data/docs/mirror")), 201, nil)

	// 方向 2：先有镜像任务 D（目标 root/mirrors/x），新建任务的源在该目标之内或相同 → 400
	e.call("POST", "/api/tasks", mirrorTask("d", t.TempDir(), mt(ep, "mirrors/x")), 201, nil)
	e.call("POST", "/api/tasks", mirrorTask("e", filepath.Join(root, "mirrors", "x"), mt(ep, "other")), 400, nil)
	e.call("POST", "/api/tasks", mirrorTask("e", filepath.Join(root, "mirrors", "x", "sub"), mt(ep, "other")), 400, nil)
	// 源包含某目标（目标在源里面）是已有的重叠规则之外的串联：本任务源 root/mirrors，目标 elsewhere2
	e.call("POST", "/api/tasks", mirrorTask("f", filepath.Join(root, "mirrors"), mt(ep, "elsewhere2")), 201, nil)
}

func TestAPI_NotifyChannelSecretMasked(t *testing.T) {
	e := newEnv(t)
	e.setup()
	req := map[string]any{"name": "fs", "kind": "feishu", "url": "https://open.feishu.cn/hook/abc", "secret": "FsSecret123",
		"mode": "throttle", "throttleMinutes": 0, "notifyRecovery": true, "enabled": true}
	code, b, _ := e.do("POST", "/api/notify/channels", req)
	if code != 201 || strings.Contains(string(b), "FsSecret123") || !strings.Contains(string(b), `"secret":"******"`) {
		t.Fatalf("create = %d %s", code, b)
	}
	var c struct {
		ID              string `json:"id"`
		ThrottleMinutes int    `json:"throttleMinutes"`
		NotifyRecovery  bool   `json:"notifyRecovery"`
		URL             string `json:"url"`
	}
	json.Unmarshal(b, &c)
	if c.ThrottleMinutes != 60 || !c.NotifyRecovery || c.URL != req["url"] {
		t.Fatalf("channel = %+v", c)
	}
	for _, p := range []string{"/api/notify/channels", "/api/notify/channels/" + c.ID} {
		code, b, _ := e.do("GET", p, nil)
		if code != 200 || strings.Contains(string(b), "FsSecret123") || !strings.Contains(string(b), "******") {
			t.Fatalf("GET %s = %d %s", p, code, b)
		}
	}
	req["secret"] = "******"
	req["name"] = "fs2"
	e.call("PUT", "/api/notify/channels/"+c.ID, req, 200, nil)
	got, err := e.st.GetNotifyChannel(context.Background(), c.ID)
	if err != nil || got.Secret != "FsSecret123" || got.Name != "fs2" {
		t.Fatalf("stored = %+v %v", got, err)
	}
	// 无 secret 时返回空串
	var w struct {
		Secret string `json:"secret"`
	}
	e.call("POST", "/api/notify/channels", map[string]any{"name": "wh", "kind": "webhook", "url": "http://h/x", "mode": "every", "enabled": true}, 201, &w)
	if w.Secret != "" {
		t.Fatalf("webhook secret = %q", w.Secret)
	}
	// 校验
	for _, m := range []map[string]any{
		{"name": "x", "kind": "slack", "url": "http://h", "mode": "every"},
		{"name": "x", "kind": "webhook", "url": "ftp://h/x", "mode": "every"},
		{"name": "x", "kind": "webhook", "url": "/relative", "mode": "every"},
		{"name": "x", "kind": "webhook", "url": "http://h", "mode": "sometimes"},
		{"name": "x", "kind": "webhook", "url": "http://h", "mode": "throttle", "throttleMinutes": -5},
		{"name": "x", "kind": "webhook", "url": "http://h", "mode": "digest", "digestAt": "25:00"},
		{"name": "x", "kind": "webhook", "url": "http://h", "mode": "digest"},
		{"name": "", "kind": "webhook", "url": "http://h", "mode": "every"},
	} {
		e.call("POST", "/api/notify/channels", m, 400, nil)
	}
	e.call("POST", "/api/notify/channels", map[string]any{"name": "d", "kind": "webhook", "url": "http://h", "mode": "digest", "digestAt": "09:30"}, 201, nil)
	e.call("PUT", "/api/notify/channels/nope", req, 404, nil)
	e.call("DELETE", "/api/notify/channels/"+c.ID, nil, 204, nil)
	e.call("GET", "/api/notify/channels/"+c.ID, nil, 404, nil)
	e.call("DELETE", "/api/notify/channels/"+c.ID, nil, 404, nil)
}

func TestAPI_NotifyTestSend(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var hits atomic.Int32
	var body atomic.Value
	fail := atomic.Bool{}
	recv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		b, _ := io.ReadAll(r.Body)
		body.Store(string(b))
		if fail.Load() {
			w.WriteHeader(500)
		}
	}))
	defer recv.Close()
	var c idResp
	e.call("POST", "/api/notify/channels", map[string]any{"name": "wh", "kind": "webhook", "url": recv.URL + "/hook?token=t",
		"mode": "every", "enabled": true}, 201, &c)
	var res struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	e.call("POST", "/api/notify/channels/"+c.ID+"/test", nil, 200, &res)
	if !res.OK || hits.Load() != 1 || !strings.Contains(body.Load().(string), `"event":"test"`) {
		t.Fatalf("test = %+v hits=%d body=%v", res, hits.Load(), body.Load())
	}
	// 失败：只尝试一次，返回 ok=false 和原因，不含 URL
	fail.Store(true)
	start := time.Now()
	e.call("POST", "/api/notify/channels/"+c.ID+"/test", nil, 200, &res)
	if res.OK || res.Error == "" || hits.Load() != 2 || strings.Contains(res.Error, "token=t") || time.Since(start) > 5*time.Second {
		t.Fatalf("fail test = %+v hits=%d", res, hits.Load())
	}
	e.call("POST", "/api/notify/channels/nope/test", nil, 404, nil)
}

func TestAPI_RepoInsideMirrorTargetRejected(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, root := e.localEndpoint()
	e.call("POST", "/api/tasks", mirrorTask("m", t.TempDir(), mt(ep, "backup")), 201, nil)
	// create：仓库在镜像目标里面 / 包含镜像目标 / 等于镜像目标
	for _, sub := range []string{"backup/kopia", "", "/backup/"} {
		if _, code := e.repo(ep, sub, "pw"); code != 400 {
			t.Fatalf("create repo %q = %d, want 400", sub, code)
		}
	}
	// 另一个 local 端点，绝对路径落在同一镜像目标里
	var ep2 idResp
	e.call("POST", "/api/endpoints", map[string]any{"name": "same", "kind": "local", "path": filepath.Join(root, "backup")}, 201, &ep2)
	if _, code := e.repo(ep2.ID, "kopia", "pw"); code != 400 {
		t.Fatalf("create repo via other endpoint = %d, want 400", code)
	}
	// connect：先建好仓库再断开（数据保留），之后建镜像任务覆盖它；没有校验时 connect 会成功（201）。
	other, oroot := e.localEndpoint()
	seed, code := e.repo(other, "mir/x", "pw")
	if code != 201 {
		t.Fatalf("seed repo = %d", code)
	}
	e.call("DELETE", "/api/repos/"+seed.ID, nil, 204, nil)
	e.call("POST", "/api/tasks", mirrorTask("m2", t.TempDir(), mt(other, "mir")), 201, nil)
	var ep3 idResp
	e.call("POST", "/api/endpoints", map[string]any{"name": "alias", "kind": "local", "path": filepath.Join(oroot, "mir")}, 201, &ep3)
	for _, c := range []struct{ ep, sub string }{{other, "mir/x"}, {ep3.ID, "x"}} {
		code, b, _ := e.do("POST", "/api/repos", map[string]any{"name": "c", "endpointId": c.ep, "subPath": c.sub, "password": "pw", "mode": "connect"})
		if code != 400 || !strings.Contains(string(b), "镜像") {
			t.Fatalf("connect %s/%s = %d %s", c.ep, c.sub, code, b)
		}
	}
	// 不重叠的位置不受影响
	if _, code := e.repo(ep, "elsewhere", "pw"); code != 201 {
		t.Fatalf("non-overlapping repo = %d", code)
	}
}

func TestAPI_ReferencedEndpointLocationChangeRejected(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, root := e.localEndpoint()
	e.call("POST", "/api/tasks", mirrorTask("m", t.TempDir(), mt(ep, "out")), 201, nil)
	e.call("PUT", "/api/endpoints/"+ep, map[string]any{"name": "local", "kind": "local", "path": t.TempDir()}, 409, nil)
	e.call("PUT", "/api/endpoints/"+ep, map[string]any{"name": "renamed", "kind": "local", "path": root + "/"}, 200, nil)

	// 被仓库引用的 webdav 端点：改 url/path/kind → 409；只改密码 → 200
	ctx := context.Background()
	if err := e.st.PutEndpoint(ctx, endpoint.Endpoint{ID: "dav", Name: "dav", Kind: endpoint.KindWebDAV, Path: "base",
		Params: map[string]string{"url": "https://h/dav", "user": "u"}, Secrets: map[string]string{"pass": "old"}}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.PutRepo(ctx, store.Repo{ID: "rdav", Name: "rdav", EndpointID: "dav", Password: "x"}); err != nil {
		t.Fatal(err)
	}
	dav := func(url, path, kind string) map[string]any {
		return map[string]any{"name": "dav", "kind": kind, "path": path,
			"params": map[string]string{"url": url, "user": "u2"}, "secrets": map[string]string{"pass": "NewPw"}}
	}
	e.call("PUT", "/api/endpoints/dav", dav("https://other/dav", "base", "webdav"), 409, nil)
	e.call("PUT", "/api/endpoints/dav", dav("https://h/dav", "moved", "webdav"), 409, nil)
	e.call("PUT", "/api/endpoints/dav", dav("https://h/dav", "base", "smb"), 409, nil)
	e.call("PUT", "/api/endpoints/dav", dav("https://h/dav", "base", "webdav"), 200, nil)
	got, _ := e.st.GetEndpoint(ctx, "dav")
	if got.Secrets["pass"] != "NewPw" || got.Params["user"] != "u2" {
		t.Fatalf("endpoint = %+v", got)
	}

	// s3 的 endpoint/bucket、smb 的 share 也是位置字段
	for _, c := range []struct {
		id    string
		kind  endpoint.Kind
		path  string
		key   string
		other string
	}{
		{"s3ep", endpoint.KindS3, "bkt/pre", "endpoint", "https://other.example"},
		{"s3bk", endpoint.KindS3, "bkt/pre", "bucket", "other-bucket"},
		{"smbep", endpoint.KindSMB, "Public/x", "share", "Other"},
	} {
		params := map[string]string{"host": "h", "share": "Public", "endpoint": "https://s3.example", "bucket": "b1"}
		if err := e.st.PutEndpoint(ctx, endpoint.Endpoint{ID: c.id, Name: c.id, Kind: c.kind, Path: c.path, Params: params}); err != nil {
			t.Fatal(err)
		}
		if err := e.st.PutRepo(ctx, store.Repo{ID: "r" + c.id, Name: "r" + c.id, EndpointID: c.id, Password: "x"}); err != nil {
			t.Fatal(err)
		}
		body := func(v string) map[string]any {
			p := map[string]string{}
			for k, x := range params {
				p[k] = x
			}
			p[c.key] = v
			return map[string]any{"name": c.id, "kind": string(c.kind), "path": c.path, "params": p}
		}
		e.call("PUT", "/api/endpoints/"+c.id, body(c.other), 409, nil)
		e.call("PUT", "/api/endpoints/"+c.id, body(params[c.key]), 200, nil)
	}

	// 未被引用的端点可以随意改
	free, _ := e.localEndpoint()
	e.call("PUT", "/api/endpoints/"+free, map[string]any{"name": "free", "kind": "local", "path": t.TempDir()}, 200, nil)
}

func TestAPI_ProbeMissingDirNote(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var ep idResp
	e.call("POST", "/api/endpoints", map[string]any{"name": "fresh", "kind": "local", "path": t.TempDir() + "/not-yet"}, 201, &ep)
	var got struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
		Note  string `json:"note"`
	}
	e.call("POST", "/api/endpoints/"+ep.ID+"/probe", nil, 200, &got)
	if !got.OK || !strings.Contains(got.Note, "首次使用时会自动创建") {
		t.Fatalf("probe = %+v", got)
	}
	// 存在的目录没有 note
	id, _ := e.localEndpoint()
	got.Note = ""
	e.call("POST", "/api/endpoints/"+id+"/probe", nil, 200, &got)
	if !got.OK || got.Note != "" {
		t.Fatalf("probe existing = %+v", got)
	}
}

// POST /api/tasks/{id}/cancel 停止当前运行：运行记录为 canceled「已取消」；没有运行时 409，任务不存在 404，需登录。
func TestAPI_CancelRun(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	src := t.TempDir()
	os.WriteFile(filepath.Join(src, "f.txt"), []byte("x"), 0o644)
	var tk testTask
	e.call("POST", "/api/tasks", mirrorTask("m", src, mt(ep, "out")), 201, &tk)

	e.call("POST", "/api/tasks/nope/cancel", nil, 404, nil)
	var errBody struct {
		Error string `json:"error"`
	}
	e.call("POST", "/api/tasks/"+tk.ID+"/cancel", nil, 409, &errBody)
	if errBody.Error != "任务当前没有运行" {
		t.Fatalf("409 body = %q", errBody.Error)
	}

	// 目标换成永不应答的 webdav：运行会一直挂起，直到被取消。
	done := make(chan struct{})
	hang := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-done }))
	t.Cleanup(func() { close(done); hang.Close() })
	if err := e.st.PutEndpoint(context.Background(), endpoint.Endpoint{ID: ep, Name: "dead", Kind: endpoint.KindWebDAV,
		Path: "x", Params: map[string]string{"url": hang.URL, "user": "u"}, Secrets: map[string]string{"pass": "p"}}); err != nil {
		t.Fatal(err)
	}
	type st struct {
		TaskID     string `json:"taskId"`
		Running    bool   `json:"running"`
		LastStatus string `json:"lastStatus"`
	}
	statusOf := func() st {
		var ss []st
		e.call("GET", "/api/status", nil, 200, &ss)
		for _, s := range ss {
			if s.TaskID == tk.ID {
				return s
			}
		}
		return st{}
	}
	e.call("POST", "/api/tasks/"+tk.ID+"/run", nil, 202, nil)
	deadline := time.Now().Add(30 * time.Second)
	for !statusOf().Running {
		if time.Now().After(deadline) {
			t.Fatal("task did not start")
		}
		time.Sleep(20 * time.Millisecond)
	}
	var ok struct {
		OK bool `json:"ok"`
	}
	e.call("POST", "/api/tasks/"+tk.ID+"/cancel", nil, 202, &ok)
	if !ok.OK {
		t.Fatal("cancel body ok = false")
	}
	for s := statusOf(); s.Running || s.LastStatus == ""; s = statusOf() {
		if time.Now().After(deadline) {
			t.Fatalf("run was not canceled: %+v", s)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s := statusOf(); s.LastStatus != "canceled" {
		t.Fatalf("lastStatus = %q, want canceled", s.LastStatus)
	}
	var runs []struct {
		Status  string `json:"status"`
		Message string `json:"message"`
	}
	e.call("GET", "/api/runs?task="+tk.ID, nil, 200, &runs)
	if len(runs) != 1 || runs[0].Status != "canceled" || runs[0].Message != "已取消" {
		t.Fatalf("runs = %+v", runs)
	}

	e.call("POST", "/api/logout", nil, 204, nil)
	e.call("POST", "/api/tasks/"+tk.ID+"/cancel", nil, 401, nil)
}

func TestAPI_MultiSourceTask(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	r1, _ := e.repo(ep, "a", "pw")
	dir, other := t.TempDir(), t.TempDir()
	file := filepath.Join(other, "x.conf")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	body := func(kv ...any) map[string]any {
		m := map[string]any{"name": "m", "sourcePaths": []string{dir, file}, "targetRepoIds": []string{r1.ID},
			"schedule": map[string]any{"kind": "manual"}, "enabled": true,
			"retention": map[string]any{"keepLatest": 0, "keepHourly": 24, "keepDaily": 14, "keepWeekly": 8, "keepMonthly": 12}}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}
	for name, bad := range map[string]map[string]any{
		"with sourcePath": body("sourcePath", dir), "watch": body("watch", true),
		"relative": body("sourcePaths", []string{"rel"}), "nested": body("sourcePaths", []string{dir, filepath.Join(dir, "sub")}),
		"duplicate": body("sourcePaths", []string{dir, dir + "/"}), "root": body("sourcePaths", []string{"/", dir}),
		"mirror": body("mode", "mirror", "targetRepoIds", []string{}, "mirrorTargets", []any{mt(ep, "z")}),
	} {
		if code, b, _ := e.do("POST", "/api/tasks", bad); code != 400 {
			t.Errorf("%s: code = %d %s", name, code, b)
		}
	}
	var id idResp
	e.call("POST", "/api/tasks", body(), 201, &id)
	var got struct {
		SourcePaths []string       `json:"sourcePaths"`
		Retention   map[string]int `json:"retention"`
	}
	e.call("GET", "/api/tasks/"+id.ID, nil, 200, &got)
	if len(got.SourcePaths) != 2 || got.SourcePaths[1] != file || got.Retention["keepHourly"] != 24 {
		t.Fatalf("round trip = %+v", got)
	}
	// 镜像目标不能覆盖多源任务的任何一个来源。
	mep := map[string]any{"name": "over", "kind": "local", "path": other}
	var epID idResp
	e.call("POST", "/api/endpoints", mep, 201, &epID)
	src := t.TempDir()
	if code, b, _ := e.do("POST", "/api/tasks", mirrorTask("mm", src, mt(epID.ID, ""))); code != 400 {
		t.Errorf("mirror over a source file: code = %d %s", code, b)
	}
}
