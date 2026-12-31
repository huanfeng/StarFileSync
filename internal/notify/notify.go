// Package notify 把运行结果事件按渠道规则（every / throttle / digest）发送到飞书或 Webhook。
package notify

import (
	"context"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/store"
)

// Message 是待发送的通知。Payload 是通用 Webhook 的请求体。
type Message struct {
	Title, Text string
	Payload     map[string]any
}

// Sender 把消息发到一个渠道。
type Sender interface {
	Send(ctx context.Context, ch store.NotifyChannel, msg Message) error
}

// DefaultSenders 返回内置的 feishu / webhook 发送器。
func DefaultSenders() map[string]Sender {
	return map[string]Sender{"feishu": NewFeishuSender(), "webhook": NewWebhookSender()}
}

const (
	queueCap      = 100
	digestMaxRows = 50
	// digestBufferCap 是每个渠道 digest 缓冲的上限，超出的只计数不保存。
	digestBufferCap = 200
)

type job struct {
	ch  store.NotifyChannel
	msg Message
}

type worker struct{ q chan job }

type digestEntry struct {
	line string
}

type throttleState struct {
	last       time.Time
	suppressed int
}

// Notifier 订阅运行事件并按渠道规则发送。
type Notifier struct {
	st       *store.Store
	senders  map[string]Sender
	now      func() time.Time
	nodeName string

	mu         sync.Mutex
	ctx        context.Context
	workers    map[string]*worker
	throttle   map[string]*throttleState
	digest     map[string][]digestEntry
	digestDone map[string]string // 渠道 ID -> 已汇总的日期（2006-01-02），每天最多一次
	digestDrop map[string]int    // 渠道 ID -> 缓冲已满而丢弃的条数
	wg         sync.WaitGroup
}

func New(st *store.Store, senders map[string]Sender, now func() time.Time) *Notifier {
	return &Notifier{
		st: st, senders: senders, now: now, ctx: context.Background(),
		workers:    map[string]*worker{},
		throttle:   map[string]*throttleState{},
		digest:     map[string][]digestEntry{},
		digestDone: map[string]string{},
		digestDrop: map[string]int{},
	}
}

// SetNodeName 设置消息中显示的节点名。
func (n *Notifier) SetNodeName(name string) {
	n.mu.Lock()
	n.nodeName = name
	n.mu.Unlock()
}

// Start 启动 digest 定时器（每分钟检查一次），ctx 取消后停止并让各渠道发送协程退出。
func (n *Notifier) Start(ctx context.Context) {
	n.mu.Lock()
	n.ctx = ctx
	n.mu.Unlock()
	n.wg.Add(1)
	go func() {
		defer n.wg.Done()
		t := time.NewTicker(time.Minute)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				n.tick(n.now())
			}
		}
	}()
}

func (n *Notifier) context() context.Context {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.ctx
}

// Wait 等待后台协程退出（ctx 取消之后调用）。
func (n *Notifier) Wait() { n.wg.Wait() }

func isBad(status string) bool {
	return status == "failed" || status == "partial" || status == "blocked"
}

var statusWord = map[string]string{"failed": "失败", "partial": "部分失败", "blocked": "被拦截（待确认）", "success": "已恢复"}

// Handle 处理一个运行结束事件。
func (n *Notifier) Handle(ev runner.Event) {
	recovery := ev.Run.Status == "success" && isBad(ev.PrevStatus)
	if !isBad(ev.Run.Status) && !recovery {
		return
	}
	chs, err := n.st.ListNotifyChannels(n.context())
	if err != nil {
		slog.Warn("notify: 读取渠道失败", "err", err)
		return
	}
	for _, ch := range chs {
		if !ch.Enabled || (recovery && !ch.NotifyRecovery) {
			continue
		}
		n.dispatch(ch, ev, recovery)
	}
}

// throttleKey 按渠道和任务节流；校验结果没有任务，按备份库节流。
func throttleKey(ch store.NotifyChannel, ev runner.Event) string {
	if ev.Verify {
		return ch.ID + "\x00verify:" + ev.TargetID
	}
	return ch.ID + "\x00" + ev.Task.ID
}

func (n *Notifier) dispatch(ch store.NotifyChannel, ev runner.Event, recovery bool) {
	now := n.now()
	if recovery {
		// 恢复通知发出后这一轮故障已结束：清除节流状态，新一轮故障的第一次失败不能被旧窗口吞掉。
		n.mu.Lock()
		delete(n.throttle, throttleKey(ch, ev))
		n.mu.Unlock()
	}
	switch {
	case ch.Mode == "digest":
		n.mu.Lock()
		if len(n.digest[ch.ID]) >= digestBufferCap {
			n.digestDrop[ch.ID]++
			n.mu.Unlock()
			return
		}
		n.digest[ch.ID] = append(n.digest[ch.ID], digestEntry{line: digestLine(ev, now)})
		n.mu.Unlock()
		return
	case ch.Mode == "throttle" && !recovery:
		minutes := ch.ThrottleMinutes
		if minutes <= 0 {
			minutes = 60
		}
		key := throttleKey(ch, ev)
		n.mu.Lock()
		st := n.throttle[key]
		if st != nil && now.Sub(st.last) < time.Duration(minutes)*time.Minute {
			st.suppressed++
			n.mu.Unlock()
			return
		}
		suppressed := 0
		if st != nil {
			suppressed = st.suppressed
		}
		n.throttle[key] = &throttleState{last: now}
		n.mu.Unlock()
		msg := n.buildMessage(ev, recovery)
		if suppressed > 0 {
			msg.Text += fmt.Sprintf("（期间另有 %d 次失败被合并）", suppressed)
		}
		n.enqueue(ch, msg)
		return
	}
	n.enqueue(ch, n.buildMessage(ev, recovery))
}

func (n *Notifier) buildMessage(ev runner.Event, recovery bool) Message {
	n.mu.Lock()
	node := n.nodeName
	n.mu.Unlock()
	word := statusWord[ev.Run.Status]
	if ev.Verify {
		return verifyMessage(ev, node, recovery)
	}
	title := fmt.Sprintf("[StarFileSync] 任务「%s」%s", ev.Task.Name, word)
	if recovery {
		title = fmt.Sprintf("[StarFileSync] 任务「%s」已恢复", ev.Task.Name)
	}
	text := fmt.Sprintf("任务「%s」→ 目标「%s」%s", ev.Task.Name, ev.TargetName, word)
	if ev.Run.Message != "" {
		text += "：" + ev.Run.Message
	}
	if node != "" {
		text += "\n节点：" + node
	}
	mode := string(ev.Task.Mode)
	if mode == "" {
		mode = "backup"
	}
	payload := map[string]any{
		"event":      "run_finished",
		"task":       map[string]any{"id": ev.Task.ID, "name": ev.Task.Name, "mode": mode},
		"target":     map[string]any{"kind": ev.TargetKind, "id": ev.TargetID, "name": ev.TargetName},
		"status":     ev.Run.Status,
		"message":    ev.Run.Message,
		"startedAt":  ev.Run.StartedAt.Format(time.RFC3339),
		"files":      ev.Run.Files,
		"bytes":      ev.Run.Bytes,
		"errorCount": ev.Run.ErrorCount,
	}
	if ev.Run.FinishedAt != nil {
		payload["finishedAt"] = ev.Run.FinishedAt.Format(time.RFC3339)
	} else {
		payload["finishedAt"] = nil
	}
	return Message{Title: title, Text: text, Payload: payload}
}

// digestLine 是每日汇总中的一行。
func digestLine(ev runner.Event, now time.Time) string {
	at := now.Format("01-02 15:04")
	if ev.Verify {
		return fmt.Sprintf("- 备份库「%s」完整性校验%s（%s）", ev.TargetName, verifyWord(ev), at)
	}
	return fmt.Sprintf("- 任务「%s」→ 目标「%s」%s（%s）", ev.Task.Name, ev.TargetName, statusWord[ev.Run.Status], at)
}

func verifyWord(ev runner.Event) string {
	if ev.Run.Status == "success" {
		return "已恢复正常"
	}
	return "未通过"
}

// verifyMessage 是备份库完整性校验结果的通知。
func verifyMessage(ev runner.Event, node string, recovery bool) Message {
	text := fmt.Sprintf("备份库「%s」完整性校验%s：%s", ev.TargetName, verifyWord(ev), ev.Run.Message)
	if !recovery {
		text += "\n请尽快检查存储，并确认另一份备份可用。"
	}
	if node != "" {
		text += "\n节点：" + node
	}
	return Message{
		Title: fmt.Sprintf("[StarFileSync] 备份库「%s」完整性校验%s", ev.TargetName, verifyWord(ev)),
		Text:  text,
		Payload: map[string]any{
			"event":      "verify_finished",
			"target":     map[string]any{"kind": ev.TargetKind, "id": ev.TargetID, "name": ev.TargetName},
			"status":     ev.Run.Status,
			"message":    ev.Run.Message,
			"startedAt":  ev.Run.StartedAt.Format(time.RFC3339),
			"errorCount": ev.Run.ErrorCount,
		},
	}
}

// tick 检查 digest 渠道是否需要汇总：当天已过 DigestAt 且今天还没汇总过就发，
// 因此错过整点（进程晚于 DigestAt 启动、休眠等）也会补发。
// 今天的汇总机会无论缓冲是否为空都算用掉，之后到来的事件进入次日汇总。
func (n *Notifier) tick(now time.Time) {
	chs, err := n.st.ListNotifyChannels(n.context())
	if err != nil {
		slog.Warn("notify: 读取渠道失败", "err", err)
		return
	}
	hhmm := now.Format("15:04")
	today := now.Format("2006-01-02")
	for _, ch := range chs {
		if !ch.Enabled || ch.Mode != "digest" || hhmm < ch.DigestAt {
			continue
		}
		n.mu.Lock()
		if n.digestDone[ch.ID] == today {
			n.mu.Unlock()
			continue
		}
		n.digestDone[ch.ID] = today
		entries := n.digest[ch.ID]
		dropped := n.digestDrop[ch.ID]
		delete(n.digest, ch.ID)
		delete(n.digestDrop, ch.ID)
		node := n.nodeName
		n.mu.Unlock()
		total := len(entries) + dropped
		if total == 0 {
			continue
		}
		var lines []string
		for i, e := range entries {
			if i >= digestMaxRows {
				break
			}
			lines = append(lines, e.line)
		}
		if total > len(lines) {
			lines = append(lines, fmt.Sprintf("…另有 %d 条", total-len(lines)))
		}
		text := strings.Join(lines, "\n")
		if node != "" {
			text += "\n节点：" + node
		}
		title := fmt.Sprintf("[StarFileSync] 每日汇总（%d 条）", total)
		n.enqueue(ch, Message{Title: title, Text: text, Payload: map[string]any{
			"event": "digest", "message": text, "count": total,
		}})
	}
}

// enqueue 放入渠道队列；队列满时丢弃最旧的消息。
func (n *Notifier) enqueue(ch store.NotifyChannel, msg Message) {
	n.mu.Lock()
	w := n.workers[ch.ID]
	if w == nil {
		w = &worker{q: make(chan job, queueCap)}
		n.workers[ch.ID] = w
		ctx := n.ctx
		n.wg.Add(1)
		go n.run(ctx, w)
	}
	n.mu.Unlock()
	j := job{ch: ch, msg: msg}
	for {
		select {
		case w.q <- j:
			return
		default:
		}
		select {
		case <-w.q:
			slog.Warn("notify: 渠道队列已满，丢弃最旧消息", "channel", ch.Name)
		default:
		}
	}
}

func (n *Notifier) run(ctx context.Context, w *worker) {
	defer n.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case j := <-w.q:
			if err := n.send(ctx, j.ch, j.msg); err != nil {
				slog.Warn("notify: 发送失败", "channel", j.ch.Name, "host", hostOf(j.ch.URL), "err", err)
			}
		}
	}
}

func (n *Notifier) send(ctx context.Context, ch store.NotifyChannel, msg Message) error {
	s, ok := n.senders[ch.Kind]
	if !ok {
		return fmt.Errorf("不支持的渠道类型 %q", ch.Kind)
	}
	return s.Send(ctx, ch, msg)
}

// Test 同步向渠道发送一条测试消息。只尝试一次、不重试（单次请求超时 10 秒），
// 以便 API 能及时返回结果。
func (n *Notifier) Test(ctx context.Context, channelID string) error {
	ctx = withSingleAttempt(ctx)
	ch, err := n.st.GetNotifyChannel(ctx, channelID)
	if err != nil {
		return err
	}
	n.mu.Lock()
	node := n.nodeName
	n.mu.Unlock()
	text := "这是一条测试通知，收到说明渠道配置正确。"
	if node != "" {
		text += "\n节点：" + node
	}
	return n.send(ctx, ch, Message{
		Title: "[StarFileSync] 测试通知", Text: text,
		Payload: map[string]any{"event": "test", "message": text},
	})
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}
