package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/snapshot/policy"

	"github.com/huanfeng/wind-filesync/internal/blobstore"
	"github.com/huanfeng/wind-filesync/internal/config"
	"github.com/huanfeng/wind-filesync/internal/endpoint"
	"github.com/huanfeng/wind-filesync/internal/repomgr"
	"github.com/huanfeng/wind-filesync/internal/runner"
	"github.com/huanfeng/wind-filesync/internal/store"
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
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	cfg := config.Config{DataDir: t.TempDir(), NodeName: "node"}
	st, err := store.Open(filepath.Join(cfg.DataDir, "wfs.db"))
	if err != nil {
		t.Fatal(err)
	}
	curStore.Store(st)
	m := repomgr.New(cfg, st)
	r := runner.New(st, m, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	r.Start(ctx)
	s := New(Deps{Store: st, Repos: m, Runner: r, NodeName: cfg.NodeName})
	srv := httptest.NewServer(s.Handler())
	jar, _ := cookiejar.New(nil)
	e := &testEnv{t: t, srv: srv, client: &http.Client{Jar: jar}, st: st, m: m}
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
	if !strings.Contains(c, "wfs_session=") || !strings.Contains(c, "HttpOnly") || !strings.Contains(c, "SameSite=Strict") {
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
	// connect 到已有仓库成功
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
		t.Fatalf("wfs-created repo must not warn: %v", w)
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
	var r2 repoItem
	e.call("POST", "/api/repos", map[string]any{"name": "cli", "endpointId": ep, "subPath": "w", "password": "pw", "mode": "connect"}, 201, &r2)
	if !r2.RetentionWarning {
		t.Errorf("connect response: retentionWarning = false, want true")
	}
	if w := warnings(); !w[r2.ID] {
		t.Errorf("list: retentionWarning for connected repo = false, want true: %v", w)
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
