package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/huanfeng/wind-filesync/internal/store"
)

// pausedKey 是 settings 中全局暂停的键，值 "1"/"0"，重启后保持。
const pausedKey = "paused"

func (s *Server) getPause(w http.ResponseWriter, r *http.Request) {
	v, err := s.d.Store.GetSetting(r.Context(), pausedKey)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"paused": v == "1"})
}

func (s *Server) putPause(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paused *bool `json:"paused"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if req.Paused == nil {
		writeErr(w, badf("paused is required"))
		return
	}
	val := "0"
	if *req.Paused {
		val = "1"
	}
	s.pauseMu.Lock()
	defer s.pauseMu.Unlock()
	if err := s.d.Store.SetSetting(r.Context(), pausedKey, val); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.SetPaused(*req.Paused)
	writeJSON(w, 200, map[string]bool{"paused": *req.Paused})
}

// LoadPaused 读取 settings 中保存的全局暂停状态（启动时设给 Runner）。
func LoadPaused(ctx context.Context, st *store.Store) (bool, error) {
	v, err := st.GetSetting(ctx, pausedKey)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return v == "1", err
}
