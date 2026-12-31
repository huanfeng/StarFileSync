// Package api 提供 JSON HTTP API 与管理员认证。
package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/huanfeng/starfilesync/internal/browse"
	"github.com/huanfeng/starfilesync/internal/notify"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/store"
)

const maxBodyBytes = 1 << 20

// Deps 是 API 依赖的组件。
type Deps struct {
	Store    *store.Store
	Repos    *repomgr.Manager
	Runner   *runner.Runner
	Notifier *notify.Notifier // 可为 nil：测试发送接口返回 500
	NodeName string           // 启动时的节点名（settings 中的 node_name 优先）
	Version  string
	DataDir  string
	InDocker bool
	// LocalToken 是本机令牌（见 docs/api.md 认证一节）；空表示不启用 Bearer 认证。
	LocalToken string
}

// Server 是 HTTP API 服务。
type Server struct {
	d    Deps
	auth *authState
	mux  *http.ServeMux

	// globalForever 缓存各仓库全局保留策略是否永久保留（repoID → bool），见 retentionWarning。
	globalForever sync.Map

	// pauseMu 串行化 PUT /api/pause，使 settings 与 runner 暂停状态不会交错不一致。
	pauseMu sync.Mutex
}

// New 创建 Server。
func New(d Deps) *Server {
	s := &Server{d: d, auth: newAuthState(time.Now), mux: http.NewServeMux()}
	s.routes()
	return s
}

// Handler 返回带日志与认证的 http.Handler。
func (s *Server) Handler() http.Handler { return s.logMiddleware(s.mux) }

func (s *Server) routes() {
	pub := func(pattern string, h http.HandlerFunc) { s.mux.HandleFunc(pattern, h) }
	priv := func(pattern string, h http.HandlerFunc) { s.mux.HandleFunc(pattern, s.requireLogin(h)) }

	pub("GET /api/setup/status", s.handleSetupStatus)
	pub("POST /api/setup", s.handleSetup)
	pub("POST /api/login", s.handleLogin)
	pub("POST /api/logout", s.handleLogout)

	priv("GET /api/info", s.handleInfo)
	priv("GET /api/settings", s.handleGetSettings)
	priv("PUT /api/settings", s.handlePutSettings)
	priv("POST /api/settings/password", s.handleChangePassword)

	priv("GET /api/endpoints", s.listEndpoints)
	priv("POST /api/endpoints", s.createEndpoint)
	priv("GET /api/endpoints/{id}", s.getEndpoint)
	priv("PUT /api/endpoints/{id}", s.updateEndpoint)
	priv("DELETE /api/endpoints/{id}", s.deleteEndpoint)
	priv("POST /api/endpoints/{id}/probe", s.probeEndpoint)
	priv("POST /api/endpoints/test", s.testEndpoint)
	priv("POST /api/endpoints/browse", s.browseEndpoint)
	priv("GET /api/endpoints/{id}/files", s.listEndpointFiles)

	priv("GET /api/fs/local", s.fsLocal)

	priv("GET /api/repos", s.listRepos)
	priv("GET /api/repos/locate", s.locateRepo)
	priv("POST /api/repos", s.createRepo)
	priv("DELETE /api/repos/{id}", s.deleteRepo)
	priv("GET /api/repos/{id}/recovery", s.recovery)
	priv("POST /api/repos/{id}/verify", s.verifyRepo)

	priv("GET /api/tasks", s.listTasks)
	priv("POST /api/tasks", s.createTask)
	priv("GET /api/tasks/{id}", s.getTask)
	priv("PUT /api/tasks/{id}", s.updateTask)
	priv("DELETE /api/tasks/{id}", s.deleteTask)
	priv("POST /api/tasks/{id}/run", s.runTask)
	priv("POST /api/tasks/{id}/confirm", s.confirmTask)
	priv("POST /api/tasks/{id}/cancel", s.cancelTask)
	priv("POST /api/tasks/{id}/trash/restore", s.restoreTrash)

	priv("POST /api/tasks/run-all", s.runAllTasks)

	priv("GET /api/pause", s.getPause)
	priv("PUT /api/pause", s.putPause)

	priv("GET /api/status", s.status)
	priv("GET /api/runs", s.listRuns)

	priv("GET /api/notify/channels", s.listNotifyChannels)
	priv("POST /api/notify/channels", s.createNotifyChannel)
	priv("GET /api/notify/channels/{id}", s.getNotifyChannel)
	priv("PUT /api/notify/channels/{id}", s.updateNotifyChannel)
	priv("DELETE /api/notify/channels/{id}", s.deleteNotifyChannel)
	priv("POST /api/notify/channels/{id}/test", s.testNotifyChannel)

	priv("GET /api/repos/{id}/snapshots", s.listSnapshots)
	priv("GET /api/repos/{id}/snapshots/{snap}/ls", s.lsSnapshot)
	priv("GET /api/repos/{id}/snapshots/{snap}/file", s.fileSnapshot)
	priv("GET /api/repos/{id}/snapshots/{snap}/zip", s.zipSnapshot)
	priv("POST /api/repos/{id}/snapshots/{snap}/restore", s.restoreSnapshot)

	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})
}

// statusWriter 记录状态码供日志使用，同时保持 Flusher 能力。
type statusWriter struct {
	http.ResponseWriter
	code int
}

func (w *statusWriter) WriteHeader(c int) {
	w.code = c
	w.ResponseWriter.WriteHeader(c)
}

func (w *statusWriter) Flush() {
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

// logMiddleware 只记录方法、路径、状态码和耗时，不记录请求体与查询串。
func (s *Server) logMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		sw := &statusWriter{ResponseWriter: w, code: http.StatusOK}
		next.ServeHTTP(sw, r)
		slog.Debug("http", "method", r.Method, "path", r.URL.Path, "status", sw.code, "dur", time.Since(start))
	})
}

// badRequest 标记应映射为 400 的错误。
type badRequest struct{ msg string }

func (e *badRequest) Error() string { return e.msg }

func badf(format string, a ...any) error { return &badRequest{fmt.Sprintf(format, a...)} }

// conflict 标记应映射为 409 的错误。
type conflict struct{ msg string }

func (e *conflict) Error() string { return e.msg }

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if v != nil {
		json.NewEncoder(w).Encode(v)
	}
}

func writeError(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// writeErr 按错误类型映射状态码。未识别的错误按 500 返回并记入日志。
func writeErr(w http.ResponseWriter, err error) {
	var br *badRequest
	var cf *conflict
	switch {
	case errors.As(err, &br):
		writeError(w, http.StatusBadRequest, br.msg)
	case errors.As(err, &cf):
		writeError(w, http.StatusConflict, cf.msg)
	case errors.Is(err, store.ErrNotFound), errors.Is(err, browse.ErrNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrInUse), errors.Is(err, repomgr.ErrRepoExists):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, browse.ErrBadPath), errors.Is(err, browse.ErrNotDir), errors.Is(err, browse.ErrIsDir):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		slog.Error("api: internal error", "err", err)
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}

// classify 返回已识别错误（可由 writeErr 映射为非 500 状态码），无法识别时返回 nil。
func classify(err error) error {
	switch {
	case errors.Is(err, store.ErrNotFound), errors.Is(err, browse.ErrNotFound),
		errors.Is(err, store.ErrInUse), errors.Is(err, repomgr.ErrRepoExists),
		errors.Is(err, browse.ErrBadPath), errors.Is(err, browse.ErrNotDir), errors.Is(err, browse.ErrIsDir):
		return err
	}
	return nil
}

// decode 读取 JSON 请求体：限长 1 MiB，拒绝未知字段与多余内容。
func decode(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return badf("invalid request body: %v", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return badf("invalid request body: unexpected trailing data")
	}
	return nil
}
