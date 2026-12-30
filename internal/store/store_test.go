package store

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/schedule"
)

func openTemp(t *testing.T) *Store {
	t.Helper()
	s, err := Open(filepath.Join(t.TempDir(), "starfilesync.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func davEndpoint(id string) endpoint.Endpoint {
	return endpoint.Endpoint{
		ID: id, Name: "dav", Kind: endpoint.KindWebDAV, Path: "/backup",
		Params:  map[string]string{"url": "https://dav.example", "user": "u"},
		Secrets: map[string]string{"pass": "hunter2"},
	}
}

func TestStore_EndpointRoundTrip(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	e := davEndpoint("e1")
	if err := s.PutEndpoint(ctx, e); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetEndpoint(ctx, "e1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, e) {
		t.Fatalf("got %+v want %+v", got, e)
	}
	list, err := s.ListEndpoints(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("list=%v err=%v", list, err)
	}
	if _, err := s.GetEndpoint(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	if err := s.DeleteEndpoint(ctx, "e1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetEndpoint(ctx, "e1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound after delete, got %v", err)
	}
}

func TestStore_PutEndpointGeneratesID(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	e := davEndpoint("")
	if err := s.PutEndpoint(ctx, e); err != nil {
		t.Fatal(err)
	}
	list, _ := s.ListEndpoints(ctx)
	if len(list) != 1 || list[0].ID == "" {
		t.Fatalf("list=%+v", list)
	}
}

func TestStore_PutEndpointKeepsMaskedSecret(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if err := s.PutEndpoint(ctx, davEndpoint("e1")); err != nil {
		t.Fatal(err)
	}
	e := davEndpoint("e1")
	e.Name = "renamed"
	e.Secrets = map[string]string{"pass": "******"}
	if err := s.PutEndpoint(ctx, e); err != nil {
		t.Fatal(err)
	}
	got, _ := s.GetEndpoint(ctx, "e1")
	if got.Secrets["pass"] != "hunter2" || got.Name != "renamed" {
		t.Fatalf("got %+v", got)
	}
}

func TestStore_DeleteEndpointInUse(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	_ = s.PutEndpoint(ctx, davEndpoint("e1"))
	if err := s.PutRepo(ctx, Repo{ID: "r1", Name: "r", EndpointID: "e1", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteEndpoint(ctx, "e1"); !errors.Is(err, ErrInUse) {
		t.Fatalf("want ErrInUse, got %v", err)
	}
}

func TestStore_RepoRoundTripAndPasswordNotInJSON(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	_ = s.PutEndpoint(ctx, davEndpoint("e1"))
	r := Repo{ID: "r1", Name: "r", EndpointID: "e1", SubPath: "sub", Password: "pw", Maintainer: true}
	if err := s.PutRepo(ctx, r); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetRepo(ctx, "r1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Password != "pw" || !got.Maintainer || got.SubPath != "sub" || got.CreatedAt.IsZero() {
		t.Fatalf("got %+v", got)
	}
	b, _ := json.Marshal(got)
	if strings.Contains(string(b), "pw") {
		t.Fatalf("json leaks password: %s", b)
	}
	if _, err := s.GetRepo(ctx, "x"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	// repo 引用不存在的 endpoint 应被外键拒绝
	if err := s.PutRepo(ctx, Repo{ID: "r2", Name: "r", EndpointID: "missing"}); err == nil {
		t.Fatal("expected FK error")
	}
}

func TestStore_TaskRoundTripAndRepoInUse(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	_ = s.PutEndpoint(ctx, davEndpoint("e1"))
	_ = s.PutRepo(ctx, Repo{ID: "r1", Name: "r", EndpointID: "e1", Password: "pw"})
	task := Task{
		ID: "t1", Name: "docs", SourcePath: "/home/u/docs",
		TargetRepoIDs: []string{"r1"},
		Schedule:      schedule.Spec{Kind: schedule.KindDaily, At: "02:00"},
		Excludes:      []string{"*.tmp"},
		Retention:     &Retention{KeepLatest: 5, KeepDaily: 7},
		Enabled:       true,
		Mode:          ModeBackup, MirrorTargets: []MirrorTarget{},
	}
	if err := s.PutTask(ctx, task); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTask(ctx, "t1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, task) {
		t.Fatalf("got %+v want %+v", got, task)
	}
	task2 := Task{ID: "t2", Name: "n", SourcePath: "/x", Schedule: schedule.Spec{Kind: schedule.KindManual}}
	_ = s.PutTask(ctx, task2)
	g2, _ := s.GetTask(ctx, "t2")
	if g2.Retention != nil {
		t.Fatalf("retention should be nil: %+v", g2.Retention)
	}
	if l, _ := s.ListTasks(ctx); len(l) != 2 {
		t.Fatalf("list=%v", l)
	}
	if err := s.DeleteRepo(ctx, "r1"); !errors.Is(err, ErrInUse) {
		t.Fatalf("want ErrInUse, got %v", err)
	}
	if err := s.DeleteTask(ctx, "t1"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteRepo(ctx, "r1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetTask(ctx, "t1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func setupRunFixtures(t *testing.T, s *Store) {
	ctx := context.Background()
	_ = s.PutEndpoint(ctx, davEndpoint("e1"))
	_ = s.PutRepo(ctx, Repo{ID: "r1", Name: "r", EndpointID: "e1"})
	_ = s.PutTask(ctx, Task{ID: "t1", Name: "n", SourcePath: "/x", TargetRepoIDs: []string{"r1"}})
}

func TestStore_RunsLifecycle(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	setupRunFixtures(t, s)
	id, err := s.StartRun(ctx, "t1", "r1")
	if err != nil {
		t.Fatal(err)
	}
	runs, _ := s.ListRuns(ctx, "t1", 10, 0)
	if len(runs) != 1 || runs[0].Status != "running" || runs[0].FinishedAt != nil {
		t.Fatalf("runs=%+v", runs)
	}
	fin := time.Now().UTC().Truncate(time.Second)
	want := Run{
		ID: id, TaskID: "t1", RepoID: "r1", Status: "partial",
		StartedAt: runs[0].StartedAt, FinishedAt: &fin,
		Files: 10, Bytes: 2048, ErrorCount: 2, Message: "2 errors",
		FailedPaths: []string{"/x/a", "/x/b"}, SnapshotID: "snap1",
	}
	if err := s.FinishRun(ctx, want); err != nil {
		t.Fatal(err)
	}
	runs, _ = s.ListRuns(ctx, "t1", 10, 0)
	if len(runs) != 1 {
		t.Fatalf("runs=%+v", runs)
	}
	got := runs[0]
	if got.FinishedAt == nil || !got.FinishedAt.Equal(fin) {
		t.Fatalf("finished=%v", got.FinishedAt)
	}
	want.TargetKind = "repo"
	got.FinishedAt, want.FinishedAt = nil, nil
	if !got.StartedAt.Equal(want.StartedAt) {
		t.Fatalf("started %v vs %v", got.StartedAt, want.StartedAt)
	}
	got.StartedAt, want.StartedAt = time.Time{}, time.Time{}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v want %+v", got, want)
	}
	// 空 taskID = 全部；按 started_at 降序
	id2, _ := s.StartRun(ctx, "t1", "r1")
	all, _ := s.ListRuns(ctx, "", 10, 0)
	if len(all) != 2 || all[0].ID != id2 {
		t.Fatalf("all=%+v", all)
	}
	page, _ := s.ListRuns(ctx, "", 1, 1)
	if len(page) != 1 || page[0].ID != id {
		t.Fatalf("page=%+v", page)
	}
}

func TestStore_MarkStaleRunsFailed(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	setupRunFixtures(t, s)
	id, _ := s.StartRun(ctx, "t1", "r1")
	if err := s.MarkStaleRunsFailed(ctx); err != nil {
		t.Fatal(err)
	}
	runs, _ := s.ListRuns(ctx, "t1", 10, 0)
	if runs[0].ID != id || runs[0].Status != "failed" || runs[0].Message != "interrupted" || runs[0].FinishedAt == nil {
		t.Fatalf("run=%+v", runs[0])
	}
}

func TestStore_Settings(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if _, err := s.GetSetting(ctx, "k"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("got %v", err)
	}
	_ = s.SetSetting(ctx, "k", "v1")
	_ = s.SetSetting(ctx, "k", "v2")
	if v, _ := s.GetSetting(ctx, "k"); v != "v2" {
		t.Fatalf("v=%q", v)
	}
}

func TestStore_FilePerm0600(t *testing.T) {
	p := filepath.Join(t.TempDir(), "starfilesync.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("perm=%o", fi.Mode().Perm())
	}
}

func TestStore_ReopenIsIdempotent(t *testing.T) {
	p := filepath.Join(t.TempDir(), "starfilesync.db")
	s, err := Open(p)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(p)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
}

func TestStore_TaskM2Fields(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	_ = s.PutEndpoint(ctx, davEndpoint("e1"))
	in := Task{ID: "m1", Name: "m", Mode: ModeMirror, SourceEndpointID: "e1", SourcePath: "sub",
		MirrorTargets: []MirrorTarget{{EndpointID: "e1", SubPath: "x"}},
		Mirror:        MirrorOptions{DeleteMinFiles: 10, DeleteRatio: 0.2, TrashDays: 7}, Watch: true}
	if err := s.PutTask(ctx, in); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTask(ctx, "m1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.MirrorTargets, in.MirrorTargets) || got.Mode != ModeMirror ||
		got.Mirror != in.Mirror || !got.Watch || got.SourceEndpointID != "e1" {
		t.Fatalf("got %+v", got)
	}
	if d := (MirrorOptions{}).WithDefaults(); d.DeleteMinFiles != 50 || d.DeleteRatio != 0.10 || d.TrashDays != 0 {
		t.Fatalf("defaults %+v", d)
	}
}

func TestStore_OldTaskDefaultsBackup(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	if _, err := s.db.Exec(`INSERT INTO tasks(id,name,source_path) VALUES ('old','o','/x')`); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetTask(ctx, "old")
	if err != nil {
		t.Fatal(err)
	}
	if got.Mode != ModeBackup || got.Watch || len(got.MirrorTargets) != 0 {
		t.Fatalf("got %+v", got)
	}
}

func TestStore_RunTargetKind(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	setupRunFixtures(t, s)
	a, _ := s.StartRun(ctx, "t1", "r1")
	b, err := s.StartRunTarget(ctx, "t1", "endpoint", "e1")
	if err != nil {
		t.Fatal(err)
	}
	runs, _ := s.ListRuns(ctx, "t1", 10, 0)
	kinds := map[int64]string{}
	for _, r := range runs {
		kinds[r.ID] = r.TargetKind
	}
	if kinds[a] != "repo" || kinds[b] != "endpoint" {
		t.Fatalf("kinds=%v", kinds)
	}
}

func TestStore_NotifyChannelSecretMasked(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	c := NotifyChannel{ID: "c1", Name: "f", Kind: "feishu", URL: "https://x", Secret: "s3", Mode: "throttle",
		ThrottleMinutes: 60, DigestAt: "09:00", NotifyRecovery: true, Enabled: true}
	if err := s.PutNotifyChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	c.Secret = "******"
	c.Name = "f2"
	if err := s.PutNotifyChannel(ctx, c); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetNotifyChannel(ctx, "c1")
	if err != nil || got.Secret != "s3" || got.Name != "f2" || !got.NotifyRecovery || got.ThrottleMinutes != 60 {
		t.Fatalf("got %+v err=%v", got, err)
	}
	if b, _ := json.Marshal(got); strings.Contains(string(b), "s3") {
		t.Fatalf("secret leaked: %s", b)
	}
	l, _ := s.ListNotifyChannels(ctx)
	if len(l) != 1 {
		t.Fatal(l)
	}
	if err := s.DeleteNotifyChannel(ctx, "c1"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.GetNotifyChannel(ctx, "c1"); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
}

func TestStore_DeleteEndpointInUseByMirror(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	_ = s.PutEndpoint(ctx, davEndpoint("src"))
	_ = s.PutEndpoint(ctx, davEndpoint("dst"))
	_ = s.PutEndpoint(ctx, davEndpoint("free"))
	_ = s.PutTask(ctx, Task{ID: "m", Name: "m", Mode: ModeMirror, SourceEndpointID: "src",
		MirrorTargets: []MirrorTarget{{EndpointID: "dst"}}})
	for _, id := range []string{"src", "dst"} {
		if err := s.DeleteEndpoint(ctx, id); !errors.Is(err, ErrInUse) {
			t.Fatalf("%s: want ErrInUse, got %v", id, err)
		}
	}
	if err := s.DeleteEndpoint(ctx, "free"); err != nil {
		t.Fatal(err)
	}
}

// PruneRuns 只裁剪指定任务：保留最新 keep 条，删除更早的已结束记录，running 记录始终保留。
func TestStore_PruneRuns(t *testing.T) {
	ctx := context.Background()
	s := openTemp(t)
	ids := map[string][]int64{}
	for i := 0; i < 25; i++ {
		for _, task := range []string{"a", "b", "c"} {
			id, err := s.StartRunTarget(ctx, task, "endpoint", "e1")
			if err != nil {
				t.Fatal(err)
			}
			ids[task] = append(ids[task], id)
			if task == "a" && i == 0 {
				continue // 最早的一条保持 running
			}
			if err := s.FinishRun(ctx, Run{ID: id, Status: "success"}); err != nil {
				t.Fatal(err)
			}
		}
	}
	n, err := s.PruneRuns(ctx, "a", 10)
	if err != nil {
		t.Fatal(err)
	}
	if n != 14 {
		t.Errorf("deleted %d, want 14 (15 beyond keep, 1 still running)", n)
	}
	runs, _ := s.ListRuns(ctx, "a", 0, 0)
	got := map[int64]bool{}
	for _, r := range runs {
		got[r.ID] = true
	}
	if len(runs) != 11 || !got[ids["a"][0]] {
		t.Errorf("task a has %d runs (running kept: %v), want 11 incl. running", len(runs), got[ids["a"][0]])
	}
	for _, id := range ids["a"][15:] {
		if !got[id] {
			t.Errorf("newest run %d was pruned", id)
		}
	}
	for _, task := range []string{"b", "c"} {
		if rs, _ := s.ListRuns(ctx, task, 0, 0); len(rs) != 25 {
			t.Errorf("task %s has %d runs, want 25 (untouched)", task, len(rs))
		}
	}
}
