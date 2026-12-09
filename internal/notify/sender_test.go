package notify

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/huanfeng/wind-filesync/internal/store"
)

func TestFeishu_Sign(t *testing.T) {
	// 独立的最小实现：与生产函数无关。
	ts, secret := "1599360473", "demo"
	m := hmac.New(sha256.New, []byte(ts+"\n"+secret))
	m.Write(nil)
	want := base64.StdEncoding.EncodeToString(m.Sum(nil))

	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		json.Unmarshal(b, &body)
		w.Write([]byte(`{"code":0}`))
	}))
	defer srv.Close()
	s := NewFeishuSender()
	s.now = func() time.Time { return time.Unix(1599360473, 0) }
	err := s.Send(context.Background(), store.NotifyChannel{URL: srv.URL, Secret: secret}, Message{Title: "T", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if body["timestamp"] != ts || body["sign"] != want || body["msg_type"] != "text" {
		t.Fatalf("body=%v want sign %s", body, want)
	}
	if body["content"].(map[string]any)["text"] != "T\nhello" {
		t.Fatalf("content=%v", body["content"])
	}
}

func TestFeishu_NonZeroCodeFails(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Write([]byte(`{"code":19021,"msg":"sign match fail"}`))
	}))
	defer srv.Close()
	s := NewFeishuSender()
	s.p.sleep = func(context.Context, time.Duration) {}
	if err := s.Send(context.Background(), store.NotifyChannel{URL: srv.URL}, Message{}); err == nil {
		t.Fatal("期望错误")
	}
	if calls != 3 {
		t.Fatalf("calls=%d", calls)
	}
}

func TestWebhook_PayloadAndRetry(t *testing.T) {
	var mu sync.Mutex
	var bodies []map[string]any
	var ct string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		json.Unmarshal(b, &m)
		mu.Lock()
		bodies = append(bodies, m)
		n := len(bodies)
		ct = r.Header.Get("Content-Type")
		mu.Unlock()
		if n < 3 {
			w.WriteHeader(500)
		}
	}))
	defer srv.Close()
	var sleeps []time.Duration
	s := NewWebhookSender()
	s.p.sleep = func(_ context.Context, d time.Duration) { sleeps = append(sleeps, d) }
	err := s.Send(context.Background(), store.NotifyChannel{URL: srv.URL},
		Message{Payload: map[string]any{"event": "run_finished", "status": "failed"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(bodies) != 3 || bodies[2]["event"] != "run_finished" || ct != "application/json" {
		t.Fatalf("bodies=%v ct=%s", bodies, ct)
	}
	if len(sleeps) != 2 || sleeps[0] != time.Second || sleeps[1] != 2*time.Second {
		t.Fatalf("sleeps=%v", sleeps)
	}
}

func TestWebhook_SingleAttemptNoRetry(t *testing.T) {
	var mu sync.Mutex
	hits := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		mu.Unlock()
		w.WriteHeader(500)
	}))
	defer srv.Close()
	s := NewWebhookSender()
	s.p.sleep = func(context.Context, time.Duration) { t.Error("must not sleep/retry") }
	err := s.Send(withSingleAttempt(context.Background()), store.NotifyChannel{URL: srv.URL}, Message{})
	if err == nil || hits != 1 {
		t.Fatalf("err=%v hits=%d", err, hits)
	}
}
