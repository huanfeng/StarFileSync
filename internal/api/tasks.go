package api

import (
	"context"
	"net/http"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/huanfeng/wind-filesync/internal/schedule"
	"github.com/huanfeng/wind-filesync/internal/store"
)

type retentionDTO struct {
	KeepLatest  int `json:"keepLatest"`
	KeepDaily   int `json:"keepDaily"`
	KeepWeekly  int `json:"keepWeekly"`
	KeepMonthly int `json:"keepMonthly"`
}

type taskDTO struct {
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	SourcePath    string        `json:"sourcePath"`
	TargetRepoIDs []string      `json:"targetRepoIds"`
	Schedule      schedule.Spec `json:"schedule"`
	Excludes      []string      `json:"excludes"`
	Retention     *retentionDTO `json:"retention"`
	Enabled       bool          `json:"enabled"`
}

func toTaskDTO(t store.Task) taskDTO {
	d := taskDTO{ID: t.ID, Name: t.Name, SourcePath: t.SourcePath, TargetRepoIDs: t.TargetRepoIDs,
		Schedule: t.Schedule, Excludes: t.Excludes, Enabled: t.Enabled}
	if d.TargetRepoIDs == nil {
		d.TargetRepoIDs = []string{}
	}
	if d.Excludes == nil {
		d.Excludes = []string{}
	}
	if t.Retention != nil {
		d.Retention = &retentionDTO{t.Retention.KeepLatest, t.Retention.KeepDaily, t.Retention.KeepWeekly, t.Retention.KeepMonthly}
	}
	return d
}

type taskReq struct {
	Name          string        `json:"name"`
	SourcePath    string        `json:"sourcePath"`
	TargetRepoIDs []string      `json:"targetRepoIds"`
	Schedule      schedule.Spec `json:"schedule"`
	Excludes      []string      `json:"excludes"`
	Retention     *retentionDTO `json:"retention"`
	Enabled       bool          `json:"enabled"`
}

// task 校验请求并转成 store.Task；与其它任务冲突（同源且共享目标仓库）返回 409。excludeID 为正在更新的任务 ID。
func (s *Server) buildTask(ctx context.Context, q taskReq, id string) (store.Task, error) {
	t := store.Task{ID: id, Name: strings.TrimSpace(q.Name), Schedule: q.Schedule, Excludes: q.Excludes, Enabled: q.Enabled}
	if t.Name == "" {
		return t, badf("name is required")
	}
	if !filepath.IsAbs(q.SourcePath) {
		return t, badf("sourcePath must be an absolute path")
	}
	t.SourcePath = filepath.Clean(q.SourcePath)
	if err := q.Schedule.Validate(); err != nil {
		return t, badf("schedule: %v", err)
	}
	if len(q.TargetRepoIDs) == 0 {
		return t, badf("targetRepoIds must not be empty")
	}
	seen := map[string]bool{}
	for _, rid := range q.TargetRepoIDs {
		if seen[rid] {
			return t, badf("duplicate target repository %q", rid)
		}
		seen[rid] = true
		if _, err := s.d.Store.GetRepo(ctx, rid); err != nil {
			return t, badf("target repository %q does not exist", rid)
		}
	}
	t.TargetRepoIDs = q.TargetRepoIDs
	if t.Excludes == nil {
		t.Excludes = []string{}
	}
	if rt := q.Retention; rt != nil {
		if rt.KeepLatest < 0 || rt.KeepDaily < 0 || rt.KeepWeekly < 0 || rt.KeepMonthly < 0 {
			return t, badf("retention values must not be negative")
		}
		t.Retention = &store.Retention{KeepLatest: rt.KeepLatest, KeepDaily: rt.KeepDaily, KeepWeekly: rt.KeepWeekly, KeepMonthly: rt.KeepMonthly}
	}
	others, err := s.d.Store.ListTasks(ctx)
	if err != nil {
		return t, err
	}
	for _, o := range others {
		if o.ID == id || filepath.Clean(o.SourcePath) != t.SourcePath {
			continue
		}
		for _, rid := range o.TargetRepoIDs {
			if seen[rid] {
				return t, &conflict{"another task (" + o.Name + ") already backs up this source to the same repository"}
			}
		}
	}
	return t, nil
}

func (s *Server) listTasks(w http.ResponseWriter, r *http.Request) {
	list, err := s.d.Store.ListTasks(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]taskDTO, 0, len(list))
	for _, t := range list {
		out = append(out, toTaskDTO(t))
	}
	writeJSON(w, 200, out)
}

func (s *Server) getTask(w http.ResponseWriter, r *http.Request) {
	t, err := s.d.Store.GetTask(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, toTaskDTO(t))
}

func (s *Server) createTask(w http.ResponseWriter, r *http.Request) {
	var req taskReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	t, err := s.buildTask(r.Context(), req, uuid.NewString())
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Store.PutTask(r.Context(), t); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Reload()
	writeJSON(w, http.StatusCreated, toTaskDTO(t))
}

func (s *Server) updateTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetTask(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	var req taskReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	t, err := s.buildTask(r.Context(), req, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Store.PutTask(r.Context(), t); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Reload()
	writeJSON(w, 200, toTaskDTO(t))
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteTask(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Reload()
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) runTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetTask(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Trigger(id)
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
