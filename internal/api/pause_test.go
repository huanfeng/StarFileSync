package api

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/huanfeng/wind-filesync/internal/schedule"
	"github.com/huanfeng/wind-filesync/internal/store"
)

type pauseResp struct {
	Paused bool `json:"paused"`
}

func TestAPI_Pause(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var p pauseResp
	e.call("GET", "/api/pause", nil, 200, &p)
	if p.Paused {
		t.Fatal("默认应为未暂停")
	}
	e.call("PUT", "/api/pause", map[string]any{"paused": true}, 200, &p)
	if !p.Paused || !e.deps.Runner.Paused() {
		t.Fatalf("PUT true: resp=%v runner=%v", p.Paused, e.deps.Runner.Paused())
	}
	e.call("GET", "/api/pause", nil, 200, &p)
	if !p.Paused {
		t.Fatal("GET 应为 true")
	}
	if v, _ := e.st.GetSetting(context.Background(), "paused"); v != "1" {
		t.Errorf("settings paused = %q, want 1", v)
	}

	e.call("PUT", "/api/pause", map[string]any{"paused": false}, 200, &p)
	if p.Paused || e.deps.Runner.Paused() {
		t.Fatal("PUT false 应恢复")
	}
	if v, _ := e.st.GetSetting(context.Background(), "paused"); v != "0" {
		t.Errorf("settings paused = %q, want 0", v)
	}
}

func TestAPI_PauseBadBody(t *testing.T) {
	e := newEnv(t)
	e.setup()
	code, _, _ := e.do("PUT", "/api/pause", map[string]any{"paused": "yes"})
	if code != 400 {
		t.Errorf("非布尔 status = %d, want 400", code)
	}
	code, _, _ = e.do("PUT", "/api/pause", map[string]any{"bogus": 1})
	if code != 400 {
		t.Errorf("未知字段 status = %d, want 400", code)
	}
}

func TestAPI_PauseRequiresLogin(t *testing.T) {
	e := newEnv(t)
	for _, m := range []string{"GET", "PUT"} {
		if code, _, _ := e.do(m, "/api/pause", map[string]any{"paused": true}); code != 401 {
			t.Errorf("%s status = %d, want 401", m, code)
		}
	}
	if code, _, _ := e.do("POST", "/api/tasks/run-all", nil); code != 401 {
		t.Errorf("run-all status = %d, want 401", code)
	}
}

func TestAPI_PauseSurvivesNewServer(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.call("PUT", "/api/pause", map[string]any{"paused": true}, 200, nil)
	e.deps.Runner.SetPaused(false) // 模拟新进程的 runner 尚未同步：GET 以 settings 为准
	var p pauseResp
	e.call("GET", "/api/pause", nil, 200, &p)
	if !p.Paused {
		t.Fatal("暂停状态应来自 settings 并在重启后保持")
	}
}

func TestAPI_RunAll(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ctx := context.Background()
	for _, tk := range []store.Task{
		{ID: "a", Name: "a", SourcePath: "/nonexistent/a", TargetRepoIDs: []string{"r1"}, Enabled: true},
		{ID: "b", Name: "b", SourcePath: "/nonexistent/b", TargetRepoIDs: []string{"r1"}, Enabled: true},
		{ID: "c", Name: "c", SourcePath: "/nonexistent/c", TargetRepoIDs: []string{"r1"}, Enabled: false},
	} {
		tk.Schedule = schedule.Spec{Kind: schedule.KindManual}
		if err := e.st.PutTask(ctx, tk); err != nil {
			t.Fatal(err)
		}
	}
	e.deps.Runner.Reload()
	var out struct {
		OK    bool `json:"ok"`
		Count int  `json:"count"`
	}
	e.call("POST", "/api/tasks/run-all", nil, 202, &out)
	if !out.OK || out.Count != 2 {
		t.Fatalf("resp = %+v, want ok count=2", out)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		na, nb := len(runIDs(t, e, "a")), len(runIDs(t, e, "b"))
		if na > 0 && nb > 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("a=%d b=%d runs, want both triggered", na, nb)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(runIDs(t, e, "c")); n != 0 {
		t.Errorf("禁用任务被触发 %d 次", n)
	}
}

func runIDs(t *testing.T, e *testEnv, task string) []int64 {
	t.Helper()
	runs, err := e.st.ListRuns(context.Background(), task, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]int64, 0, len(runs))
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	return ids
}

func TestAPI_RunAllWhilePausedStillRuns(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.st.PutTask(context.Background(), store.Task{ID: "a", Name: "a", SourcePath: "/nonexistent/a",
		TargetRepoIDs: []string{"r1"}, Enabled: true, Schedule: schedule.Spec{Kind: schedule.KindManual}})
	e.call("PUT", "/api/pause", map[string]any{"paused": true}, 200, nil)
	e.call("POST", "/api/tasks/run-all", nil, 202, nil)
	waitUntil(t, func() bool { return len(runIDs(t, e, "a")) > 0 })
}

func waitUntil(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("timeout")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestAPI_StatusLastMessage(t *testing.T) {
	e := newEnv(t)
	e.setup()
	e.st.PutTask(context.Background(), store.Task{ID: "a", Name: "a", SourcePath: "/nonexistent/a",
		TargetRepoIDs: []string{"r1"}, Enabled: true, Schedule: schedule.Spec{Kind: schedule.KindManual}})
	e.deps.Runner.Reload()
	e.call("POST", "/api/tasks/a/run", nil, 202, nil)
	var last string
	waitUntil(t, func() bool {
		var ss []struct {
			TaskID      string  `json:"taskId"`
			Running     bool    `json:"running"`
			LastStatus  string  `json:"lastStatus"`
			LastMessage *string `json:"lastMessage"`
		}
		e.call("GET", "/api/status", nil, 200, &ss)
		for _, s := range ss {
			if s.TaskID == "a" && !s.Running && s.LastStatus != "" {
				if s.LastMessage == nil {
					t.Fatal("lastMessage 字段缺失")
				}
				last = *s.LastMessage
				return true
			}
		}
		return false
	})
	if last == "" {
		t.Error("失败运行的 lastMessage 应非空")
	}
}

func TestAPI_PauseConcurrentPutConsistent(t *testing.T) {
	e := newEnv(t)
	e.setup()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func(v bool) {
			defer wg.Done()
			e.do("PUT", "/api/pause", map[string]any{"paused": v})
		}(i%2 == 0)
	}
	wg.Wait()
	var p pauseResp
	e.call("GET", "/api/pause", nil, 200, &p)
	if p.Paused != e.deps.Runner.Paused() {
		t.Fatalf("settings=%v runner=%v 不一致", p.Paused, e.deps.Runner.Paused())
	}
}
