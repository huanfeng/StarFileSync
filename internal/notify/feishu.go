package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/huanfeng/wind-filesync/internal/store"
)

// feishuSign 计算飞书自定义机器人签名：key = timestamp+"\n"+secret，消息体为空。
func feishuSign(timestamp, secret string) string {
	h := hmac.New(sha256.New, []byte(timestamp+"\n"+secret))
	return base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// FeishuSender 发送飞书自定义机器人文本消息。
type FeishuSender struct {
	p   httpPoster
	now func() time.Time
}

func NewFeishuSender() *FeishuSender { return &FeishuSender{p: newPoster(), now: time.Now} }

func (s *FeishuSender) Send(ctx context.Context, ch store.NotifyChannel, msg Message) error {
	body := map[string]any{
		"msg_type": "text",
		"content":  map[string]string{"text": msg.Title + "\n" + msg.Text},
	}
	if ch.Secret != "" {
		ts := strconv.FormatInt(s.now().Unix(), 10)
		body["timestamp"] = ts
		body["sign"] = feishuSign(ts, ch.Secret)
	}
	return s.p.post(ctx, ch.URL, body, func(b []byte) error {
		var r struct {
			Code int    `json:"code"`
			Msg  string `json:"msg"`
		}
		if err := json.Unmarshal(b, &r); err != nil {
			return nil // 非 JSON 的 2xx 视为成功
		}
		if r.Code != 0 {
			return fmt.Errorf("飞书返回 code=%d: %s", r.Code, r.Msg)
		}
		return nil
	})
}
