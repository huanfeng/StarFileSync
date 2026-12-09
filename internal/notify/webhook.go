package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"time"

	"github.com/huanfeng/wind-filesync/internal/store"
)

const (
	sendTimeout = 10 * time.Second
	maxAttempts = 3 // 首次 + 重试 2 次
)

// httpPoster 带重试地 POST JSON。check 可检查 2xx 响应体（返回非 nil 视为失败并重试）。
type httpPoster struct {
	client *http.Client
	sleep  func(context.Context, time.Duration)
}

func newPoster() httpPoster {
	return httpPoster{client: &http.Client{Timeout: sendTimeout}, sleep: sleepCtx}
}

func sleepCtx(ctx context.Context, d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
	case <-t.C:
	}
}

// singleAttemptKey 标记 ctx 只尝试一次、不重试（测试发送用，保证接口及时返回）。
type singleAttemptKey struct{}

func withSingleAttempt(ctx context.Context) context.Context {
	return context.WithValue(ctx, singleAttemptKey{}, true)
}

func attempts(ctx context.Context) int {
	if ctx.Value(singleAttemptKey{}) != nil {
		return 1
	}
	return maxAttempts
}

func (p httpPoster) post(ctx context.Context, rawURL string, body any, check func([]byte) error) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	n := attempts(ctx)
	var last error
	backoff := time.Second
	for i := 0; i < n; i++ {
		if i > 0 {
			p.sleep(ctx, backoff)
			backoff *= 2
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if last = p.once(ctx, rawURL, data, check); last == nil {
			return nil
		}
	}
	if n == 1 {
		return fmt.Errorf("发送失败: %w", last)
	}
	return fmt.Errorf("发送失败（已尝试 %d 次）: %w", n, last)
}

func (p httpPoster) once(ctx context.Context, rawURL string, data []byte, check func([]byte) error) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, rawURL, bytes.NewReader(data))
	if err != nil {
		return errors.New("无效的 URL")
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		// url.Error 会带上完整 URL（可能含 token），只保留底层错误。
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return err
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if check != nil {
		return check(b)
	}
	return nil
}

// WebhookSender 发送通用 Webhook：POST Message.Payload。
type WebhookSender struct{ p httpPoster }

func NewWebhookSender() *WebhookSender { return &WebhookSender{p: newPoster()} }

func (s *WebhookSender) Send(ctx context.Context, ch store.NotifyChannel, msg Message) error {
	return s.p.post(ctx, ch.URL, msg.Payload, nil)
}
