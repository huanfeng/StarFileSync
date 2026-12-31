package notify

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/store"
)

type fakeSender struct {
	mu    sync.Mutex
	got   []Message
	block chan struct{}
}

func (f *fakeSender) Send(ctx context.Context, ch store.NotifyChannel, msg Message) error {
	if f.block != nil && ch.ID == "slow" {
		select {
		case <-f.block:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	f.mu.Lock()
	f.got = append(f.got, msg)
	f.mu.Unlock()
	return nil
}

func (f *fakeSender) texts() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, m := range f.got {
		out = append(out, m.Text)
	}
	return out
}

type clock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clock) now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.t }
func (c *clock) add(d time.Duration) {
	c.mu.Lock()
	c.t = c.t.Add(d)
	c.mu.Unlock()
}

func setup(t *testing.T, chs ...store.NotifyChannel) (*Notifier, *fakeSender, *clock) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	for _, c := range chs {
		c.Kind = "fake"
		c.Enabled = true
		if err := st.PutNotifyChannel(context.Background(), c); err != nil {
			t.Fatal(err)
		}
	}
	fs := &fakeSender{}
	clk := &clock{t: time.Date(2026, 12, 8, 8, 0, 0, 0, time.Local)}
	n := New(st, map[string]Sender{"fake": fs}, clk.now)
	n.SetNodeName("node1")
	ctx, cancel := context.WithCancel(context.Background())
	n.Start(ctx)
	t.Cleanup(func() { cancel(); n.Wait() })
	return n, fs, clk
}

func ev(status, prev string) runner.Event {
	return runner.Event{
		Task: store.Task{ID: "t1", Name: "文档"}, TargetKind: "endpoint", TargetID: "e1", TargetName: "nas/docs",
		Run: store.Run{Status: status, Message: "boom"}, PrevStatus: prev,
	}
}

func waitN(t *testing.T, fs *fakeSender, n int) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if len(fs.texts()) >= n {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("等待 %d 条消息超时，实际 %v", n, fs.texts())
}

func settle() { time.Sleep(100 * time.Millisecond) }

func TestNotify_EveryMode(t *testing.T) {
	n, fs, _ := setup(t, store.NotifyChannel{ID: "c1", Name: "c1", Mode: "every"})
	n.Handle(ev("failed", ""))
	n.Handle(ev("partial", "failed"))
	n.Handle(ev("blocked", ""))
	n.Handle(ev("success", "success")) // 无事发生
	n.Handle(ev("canceled", ""))
	waitN(t, fs, 3)
	settle()
	got := fs.texts()
	if len(got) != 3 {
		t.Fatalf("got %v", got)
	}
	if !strings.Contains(got[0], "任务「文档」→ 目标「nas/docs」失败：boom") || !strings.Contains(got[0], "node1") {
		t.Errorf("text=%q", got[0])
	}
}

func TestNotify_ThrottleMode(t *testing.T) {
	n, fs, clk := setup(t, store.NotifyChannel{ID: "c1", Name: "c1", Mode: "throttle", ThrottleMinutes: 60})
	for i := 0; i < 3; i++ {
		n.Handle(ev("failed", ""))
		clk.add(10 * time.Minute)
	}
	waitN(t, fs, 1)
	settle()
	if len(fs.texts()) != 1 {
		t.Fatalf("应只发 1 次: %v", fs.texts())
	}
	clk.add(31 * time.Minute) // 距首次 61 分钟
	n.Handle(ev("failed", ""))
	waitN(t, fs, 2)
	if got := fs.texts()[1]; !strings.Contains(got, "期间另有 2 次失败被合并") {
		t.Errorf("text=%q", got)
	}
}

func TestNotify_DigestMode(t *testing.T) {
	n, fs, clk := setup(t, store.NotifyChannel{ID: "c1", Name: "c1", Mode: "digest", DigestAt: "09:00"})
	n.Handle(ev("failed", ""))
	n.Handle(ev("blocked", ""))
	settle()
	if len(fs.texts()) != 0 {
		t.Fatal("汇总前不应发送")
	}
	n.tick(clk.now()) // 08:00，未到点
	clk.add(time.Hour)
	n.tick(clk.now()) // 09:00
	n.tick(clk.now()) // 同一分钟重复不再发
	waitN(t, fs, 1)
	settle()
	got := fs.texts()
	if len(got) != 1 || strings.Count(got[0], "\n- ")+1 < 2 || !strings.Contains(got[0], "被拦截") {
		t.Fatalf("got %q", got)
	}
	// 次日无事件：不发
	clk.add(24 * time.Hour)
	n.tick(clk.now())
	settle()
	if len(fs.texts()) != 1 {
		t.Fatal("无事件不应发送")
	}
}

func TestNotify_Recovery(t *testing.T) {
	n, fs, _ := setup(t,
		store.NotifyChannel{ID: "on", Name: "on", Mode: "every", NotifyRecovery: true},
		store.NotifyChannel{ID: "off", Name: "off", Mode: "every"})
	n.Handle(ev("success", "failed"))
	waitN(t, fs, 1)
	settle()
	got := fs.texts()
	if len(got) != 1 || !strings.Contains(got[0], "已恢复") {
		t.Fatalf("got %v", got)
	}
}

func TestNotify_SlowChannelDoesNotBlock(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "t.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for _, id := range []string{"slow", "fast"} {
		if err := st.PutNotifyChannel(context.Background(), store.NotifyChannel{ID: id, Name: id, Kind: "fake", Mode: "every", Enabled: true}); err != nil {
			t.Fatal(err)
		}
	}
	fs := &fakeSender{block: make(chan struct{})}
	n := New(st, map[string]Sender{"fake": fs}, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	n.Start(ctx)
	defer func() { cancel(); n.Wait() }()
	start := time.Now()
	n.Handle(ev("failed", ""))
	n.Handle(ev("failed", ""))
	waitN(t, fs, 2) // fast 渠道两条
	if time.Since(start) > 2*time.Second {
		t.Fatal("被慢渠道拖住")
	}
}

// 错过 DigestAt 整点（如进程晚启动）也要补发，且当天只发一次。
func TestNotify_DigestCatchUp(t *testing.T) {
	n, fs, clk := setup(t, store.NotifyChannel{ID: "c1", Name: "c1", Mode: "digest", DigestAt: "09:00"})
	n.Handle(ev("failed", ""))
	clk.add(2*time.Hour + 30*time.Minute) // 10:30，已过 09:00
	n.tick(clk.now())
	waitN(t, fs, 1)
	n.tick(clk.now())
	clk.add(time.Hour)
	n.tick(clk.now())
	settle()
	if len(fs.texts()) != 1 {
		t.Fatalf("当天应只发一次，got %d", len(fs.texts()))
	}
	// 次日 08:00 未到点不发；已过点后有新事件才发。
	clk.add(21 * time.Hour) // 次日 08:30
	n.Handle(ev("failed", ""))
	n.tick(clk.now())
	settle()
	if len(fs.texts()) != 1 {
		t.Fatal("次日未到 DigestAt 不应发送")
	}
	clk.add(time.Hour) // 09:30
	n.tick(clk.now())
	waitN(t, fs, 2)
}

func TestNotify_DigestBufferCap(t *testing.T) {
	n, fs, clk := setup(t, store.NotifyChannel{ID: "c1", Name: "c1", Mode: "digest", DigestAt: "09:00"})
	for i := 0; i < 250; i++ {
		n.Handle(ev("failed", ""))
	}
	n.mu.Lock()
	buffered := len(n.digest["c1"])
	n.mu.Unlock()
	if buffered != digestBufferCap {
		t.Fatalf("buffered=%d want %d", buffered, digestBufferCap)
	}
	clk.add(time.Hour)
	n.tick(clk.now())
	waitN(t, fs, 1)
	got := fs.texts()[0]
	if !strings.Contains(got, "另有 200 条") {
		t.Fatalf("text=%q 应含「另有 200 条」", got)
	}
	fs.mu.Lock()
	title := fs.got[0].Title
	fs.mu.Unlock()
	if !strings.Contains(title, "250 条") {
		t.Fatalf("title=%q", title)
	}
}

// 失败 → 恢复通知 → 节流窗口内再次失败：新一轮故障的第一次失败必须发出。
func TestNotify_ThrottleResetsAfterRecovery(t *testing.T) {
	n, fs, clk := setup(t, store.NotifyChannel{ID: "c1", Name: "c1", Mode: "throttle", ThrottleMinutes: 60, NotifyRecovery: true})
	n.Handle(ev("failed", ""))
	waitN(t, fs, 1)
	clk.add(5 * time.Minute)
	n.Handle(ev("success", "failed"))
	waitN(t, fs, 2)
	clk.add(5 * time.Minute) // 距首次失败仅 10 分钟，仍在 60 分钟窗口内
	n.Handle(ev("failed", "success"))
	waitN(t, fs, 3)
}

func TestNotify_Verify(t *testing.T) {
	n, fs, _ := setup(t, store.NotifyChannel{ID: "c1", Name: "c1", Mode: "throttle", NotifyRecovery: true})
	e := runner.Event{Task: store.Task{Name: "主库"}, TargetKind: "repo", TargetID: "r1", TargetName: "主库", Verify: true,
		Run: store.Run{Status: "failed", Message: "发现 1 处错误"}}
	n.Handle(e)
	other := e
	other.TargetID, other.TargetName = "r2", "副库"
	n.Handle(other) // 不同备份库分别节流
	n.Handle(e)     // 同一备份库被节流
	waitN(t, fs, 2)
	settle()
	got := fs.texts()
	if len(got) != 2 || !strings.Contains(got[0]+got[1], "备份库「主库」完整性校验未通过：发现 1 处错误") || !strings.Contains(got[0]+got[1], "副库") {
		t.Fatalf("got %v", got)
	}
}
