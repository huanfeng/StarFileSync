package api

import (
	"net/http"
	"strconv"
	"time"

	"github.com/huanfeng/wind-filesync/internal/store"
)

type progressDTO struct {
	HashedFiles   int64  `json:"hashedFiles"`
	HashedBytes   int64  `json:"hashedBytes"`
	UploadedBytes int64  `json:"uploadedBytes"`
	CurrentPath   string `json:"currentPath"`
}

type statusDTO struct {
	TaskID       string       `json:"taskId"`
	Running      bool         `json:"running"`
	Pending      bool         `json:"pending"`
	NextRun      *time.Time   `json:"nextRun"`
	Progress     *progressDTO `json:"progress"`
	LastStatus   string       `json:"lastStatus"`
	LastFinished *time.Time   `json:"lastFinished"`
	// Blocked 表示最近一次运行被防护拦下，等待 POST /api/tasks/{id}/confirm。
	Blocked        bool               `json:"blocked"`
	BlockedMessage string             `json:"blockedMessage"`
	WatchDegraded  bool               `json:"watchDegraded"`
	MirrorProgress *mirrorProgressDTO `json:"mirrorProgress"` // 仅镜像运行中非 null
	// LastMessage 是最近一次已完成运行中任一目标的非空消息（失败/部分/阻止原因），没有则 ""。
	LastMessage string `json:"lastMessage"`
}

type mirrorProgressDTO struct {
	CheckedFiles     int64 `json:"checkedFiles"`
	TransferredFiles int64 `json:"transferredFiles"`
	TransferredBytes int64 `json:"transferredBytes"`
	Deletes          int64 `json:"deletes"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	list := s.d.Runner.Status()
	out := make([]statusDTO, 0, len(list))
	for _, st := range list {
		d := statusDTO{TaskID: st.TaskID, Running: st.Running, Pending: st.Pending, NextRun: st.NextRun,
			LastStatus: st.LastStatus, LastFinished: st.LastFinished,
			Blocked: st.Blocked, BlockedMessage: st.BlockedMessage, WatchDegraded: st.WatchDegraded,
			LastMessage: st.LastMessage}
		if p := st.Progress; p != nil {
			d.Progress = &progressDTO{p.HashedFiles, p.HashedBytes, p.UploadedBytes, p.CurrentPath}
		}
		if p := st.MirrorProgress; p != nil {
			d.MirrorProgress = &mirrorProgressDTO{p.CheckedFiles, p.TransferredFiles, p.TransferredBytes, p.Deletes}
		}
		out = append(out, d)
	}
	writeJSON(w, 200, out)
}

type runDTO struct {
	ID          int64      `json:"id"`
	TaskID      string     `json:"taskId"`
	RepoID      string     `json:"repoId"`     // 目标 ID：targetKind 为 repo 时是仓库 ID，为 endpoint 时是端点 ID
	TargetKind  string     `json:"targetKind"` // "repo" | "endpoint"
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"startedAt"`
	FinishedAt  *time.Time `json:"finishedAt"`
	Files       int64      `json:"files"`
	Bytes       int64      `json:"bytes"`
	ErrorCount  int64      `json:"errorCount"`
	Message     string     `json:"message"`
	FailedPaths []string   `json:"failedPaths"`
	SnapshotID  string     `json:"snapshotId"`
}

func toRunDTO(r store.Run) runDTO {
	fp := r.FailedPaths
	if fp == nil {
		fp = []string{}
	}
	kind := r.TargetKind
	if kind == "" {
		kind = "repo"
	}
	return runDTO{r.ID, r.TaskID, r.RepoID, kind, r.Status, r.StartedAt, r.FinishedAt, r.Files, r.Bytes, r.ErrorCount, r.Message, fp, r.SnapshotID}
}

// intParam 读取非负整数查询参数，缺省返回 def。
func intParam(r *http.Request, name string, def, max int) (int, error) {
	v := r.URL.Query().Get(name)
	if v == "" {
		return def, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 0 {
		return 0, badf("%s must be a non-negative integer", name)
	}
	if max > 0 && n > max {
		n = max
	}
	return n, nil
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	limit, err := intParam(r, "limit", 50, 500)
	if err == nil && limit == 0 {
		limit = 50
	}
	var offset int
	if err == nil {
		offset, err = intParam(r, "offset", 0, 0)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	runs, err := s.d.Store.ListRuns(r.Context(), r.URL.Query().Get("task"), limit, offset)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]runDTO, 0, len(runs))
	for _, x := range runs {
		out = append(out, toRunDTO(x))
	}
	writeJSON(w, 200, out)
}
