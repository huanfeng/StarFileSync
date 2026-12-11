package api

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/bcrypt"

	"github.com/huanfeng/wind-filesync/internal/store"
)

// nodeNameKey 是 settings 表中节点名的键，优先于 --node-name。
const nodeNameKey = "node_name"

// ResolveNodeName 返回生效的节点名：settings 中的 node_name 非空则用它，否则用 fallback。
func ResolveNodeName(ctx context.Context, st *store.Store, fallback string) (string, error) {
	v, err := st.GetSetting(ctx, nodeNameKey)
	if errors.Is(err, store.ErrNotFound) {
		return fallback, nil
	}
	if err != nil {
		return "", err
	}
	if v = strings.TrimSpace(v); v == "" {
		return fallback, nil
	}
	return v, nil
}

func (s *Server) nodeName(r *http.Request) (string, error) {
	return ResolveNodeName(r.Context(), s.d.Store, s.d.NodeName)
}

func (s *Server) handleInfo(w http.ResponseWriter, r *http.Request) {
	name, err := s.nodeName(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"version":   s.d.Version,
		"nodeName":  name,
		"dataDir":   s.d.DataDir,
		"inDocker":  s.d.InDocker,
		"goVersion": runtime.Version(),
	})
}

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	name, err := s.nodeName(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]string{"nodeName": name})
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	var req struct {
		NodeName string `json:"nodeName"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	name := strings.TrimSpace(req.NodeName)
	if name == "" {
		writeErr(w, badf("节点名称不能为空"))
		return
	}
	if utf8.RuneCountInString(name) > 64 {
		writeErr(w, badf("节点名称不能超过 64 个字符"))
		return
	}
	if strings.ContainsAny(name, "@:/") {
		writeErr(w, badf("节点名称不能包含 @ : / 字符"))
		return
	}
	if err := s.d.Store.SetSetting(r.Context(), nodeNameKey, name); err != nil {
		writeErr(w, err)
		return
	}
	if s.d.Notifier != nil {
		s.d.Notifier.SetNodeName(name)
	}
	if s.d.Repos != nil {
		s.d.Repos.SetNodeName(name)
	}
	writeJSON(w, 200, map[string]string{"nodeName": name})
}

func (s *Server) handleChangePassword(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Old string `json:"old"`
		New string `json:"new"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	// 与 setup 共用锁，串行化写入 admin_hash，避免并发改密码互相覆盖。
	s.auth.setupMu.Lock()
	defer s.auth.setupMu.Unlock()
	// 旧密码校验与登录共用失败计数/锁定，防止持有会话者无限猜原密码。
	if !s.auth.tryBegin() {
		w.Header().Set("Retry-After", "30")
		writeError(w, http.StatusTooManyRequests, "too many failed attempts, try again later")
		return
	}
	hash, err := s.adminHash(r)
	if err != nil {
		s.auth.release()
		writeErr(w, err)
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(req.Old)) != nil {
		s.auth.fail()
		writeErr(w, badf("原密码不正确"))
		return
	}
	s.auth.succeed()
	if len(req.New) < minPasswordLen || len(req.New) > maxPasswordLen {
		writeErr(w, badf("password must be %d-%d bytes", minPasswordLen, maxPasswordLen))
		return
	}
	h, err := bcrypt.GenerateFromPassword([]byte(req.New), bcrypt.DefaultCost)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Store.SetSetting(r.Context(), adminHashKey, string(h)); err != nil {
		writeErr(w, err)
		return
	}
	if c, err := r.Cookie(cookieName); err == nil {
		s.auth.dropOthers(c.Value)
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
