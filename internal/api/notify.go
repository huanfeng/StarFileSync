package api

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
	"github.com/huanfeng/wind-filesync/internal/store"
)

// notifyTestTimeout 是测试发送的总时限（发送器单次请求超时 10 秒，测试只尝试一次）。
const notifyTestTimeout = 12 * time.Second

const defaultThrottleMinutes = 60

var hhmmRe = regexp.MustCompile(`^([01][0-9]|2[0-3]):[0-5][0-9]$`)

type notifyChannelDTO struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	URL             string `json:"url"`
	Secret          string `json:"secret"` // 响应中有值时恒为 "******"，无值为 ""
	Mode            string `json:"mode"`
	ThrottleMinutes int    `json:"throttleMinutes"`
	DigestAt        string `json:"digestAt"`
	NotifyRecovery  bool   `json:"notifyRecovery"`
	Enabled         bool   `json:"enabled"`
}

type notifyChannelReq struct {
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	URL             string `json:"url"`
	Secret          string `json:"secret"` // "******" 表示保留原值
	Mode            string `json:"mode"`
	ThrottleMinutes int    `json:"throttleMinutes"`
	DigestAt        string `json:"digestAt"`
	NotifyRecovery  bool   `json:"notifyRecovery"`
	Enabled         bool   `json:"enabled"`
}

func toNotifyChannelDTO(c store.NotifyChannel) notifyChannelDTO {
	secret := ""
	if c.Secret != "" {
		secret = endpoint.Mask
	}
	return notifyChannelDTO{ID: c.ID, Name: c.Name, Kind: c.Kind, URL: c.URL, Secret: secret, Mode: c.Mode,
		ThrottleMinutes: c.ThrottleMinutes, DigestAt: c.DigestAt, NotifyRecovery: c.NotifyRecovery, Enabled: c.Enabled}
}

func (q notifyChannelReq) channel(id string) (store.NotifyChannel, error) {
	c := store.NotifyChannel{ID: id, Name: strings.TrimSpace(q.Name), Kind: q.Kind, URL: strings.TrimSpace(q.URL),
		Secret: q.Secret, Mode: q.Mode, ThrottleMinutes: q.ThrottleMinutes, DigestAt: q.DigestAt,
		NotifyRecovery: q.NotifyRecovery, Enabled: q.Enabled}
	if c.Name == "" {
		return c, badf("name is required")
	}
	switch c.Kind {
	case "feishu":
	case "webhook":
		c.Secret = "" // 通用 Webhook 不签名
	default:
		return c, badf("kind must be \"feishu\" or \"webhook\"")
	}
	u, err := url.Parse(c.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return c, badf("url must be an absolute http(s) URL")
	}
	switch c.Mode {
	case "every", "throttle", "digest":
	default:
		return c, badf("mode must be \"every\", \"throttle\" or \"digest\"")
	}
	if c.ThrottleMinutes < 0 {
		return c, badf("throttleMinutes must not be negative")
	}
	if c.Mode == "throttle" && c.ThrottleMinutes == 0 {
		c.ThrottleMinutes = defaultThrottleMinutes
	}
	if c.DigestAt != "" && !hhmmRe.MatchString(c.DigestAt) {
		return c, badf("digestAt must be HH:MM")
	}
	if c.Mode == "digest" && c.DigestAt == "" {
		return c, badf("digestAt is required when mode is \"digest\"")
	}
	return c, nil
}

func (s *Server) listNotifyChannels(w http.ResponseWriter, r *http.Request) {
	list, err := s.d.Store.ListNotifyChannels(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]notifyChannelDTO, 0, len(list))
	for _, c := range list {
		out = append(out, toNotifyChannelDTO(c))
	}
	writeJSON(w, 200, out)
}

func (s *Server) getNotifyChannel(w http.ResponseWriter, r *http.Request) {
	c, err := s.d.Store.GetNotifyChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, toNotifyChannelDTO(c))
}

// saveNotifyChannel 校验并保存渠道，返回保存后的记录。
func (s *Server) saveNotifyChannel(ctx context.Context, w http.ResponseWriter, r *http.Request, id string) (store.NotifyChannel, bool) {
	var req notifyChannelReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return store.NotifyChannel{}, false
	}
	c, err := req.channel(id)
	if err == nil {
		err = s.d.Store.PutNotifyChannel(ctx, c)
	}
	if err == nil {
		c, err = s.d.Store.GetNotifyChannel(ctx, id)
	}
	if err != nil {
		writeErr(w, err)
		return c, false
	}
	return c, true
}

func (s *Server) createNotifyChannel(w http.ResponseWriter, r *http.Request) {
	if c, ok := s.saveNotifyChannel(r.Context(), w, r, uuid.NewString()); ok {
		writeJSON(w, http.StatusCreated, toNotifyChannelDTO(c))
	}
}

func (s *Server) updateNotifyChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetNotifyChannel(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	if c, ok := s.saveNotifyChannel(r.Context(), w, r, id); ok {
		writeJSON(w, 200, toNotifyChannelDTO(c))
	}
}

func (s *Server) deleteNotifyChannel(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteNotifyChannel(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// testNotifyChannel 同步发送一条测试消息。和 probe 一样，发送失败不是 API 错误：总是 200 {ok, error}。
func (s *Server) testNotifyChannel(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetNotifyChannel(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	if s.d.Notifier == nil {
		writeErr(w, errors.New("notifier is not configured"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), notifyTestTimeout)
	defer cancel()
	if err := s.d.Notifier.Test(ctx, id); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "error": ""})
}
