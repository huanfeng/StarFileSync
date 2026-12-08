package api

import (
	"context"
	"errors"
	"net/http"
	"path"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/huanfeng/wind-filesync/internal/backup"
	"github.com/huanfeng/wind-filesync/internal/endpoint"
	"github.com/huanfeng/wind-filesync/internal/schedule"
	"github.com/huanfeng/wind-filesync/internal/store"
)

type retentionDTO struct {
	KeepLatest  int `json:"keepLatest"`
	KeepDaily   int `json:"keepDaily"`
	KeepWeekly  int `json:"keepWeekly"`
	KeepMonthly int `json:"keepMonthly"`
}

type mirrorTargetDTO struct {
	EndpointID string `json:"endpointId"`
	SubPath    string `json:"subPath"`
}

type mirrorOptionsDTO struct {
	DeleteMinFiles int     `json:"deleteMinFiles"`
	DeleteRatio    float64 `json:"deleteRatio"`
	TrashDays      int     `json:"trashDays"`
}

type taskDTO struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Mode             string            `json:"mode"`
	SourceEndpointID string            `json:"sourceEndpointId"`
	SourcePath       string            `json:"sourcePath"`
	TargetRepoIDs    []string          `json:"targetRepoIds"`
	MirrorTargets    []mirrorTargetDTO `json:"mirrorTargets"`
	Mirror           mirrorOptionsDTO  `json:"mirror"` // 已补默认值（50 / 0.1）
	Watch            bool              `json:"watch"`
	Schedule         schedule.Spec     `json:"schedule"`
	Excludes         []string          `json:"excludes"`
	Retention        *retentionDTO     `json:"retention"`
	Enabled          bool              `json:"enabled"`
}

func toTaskDTO(t store.Task) taskDTO {
	mode := t.Mode
	if mode == "" {
		mode = store.ModeBackup
	}
	o := t.Mirror.WithDefaults()
	d := taskDTO{ID: t.ID, Name: t.Name, Mode: string(mode), SourceEndpointID: t.SourceEndpointID, SourcePath: t.SourcePath,
		TargetRepoIDs: t.TargetRepoIDs, MirrorTargets: make([]mirrorTargetDTO, 0, len(t.MirrorTargets)),
		Mirror: mirrorOptionsDTO{o.DeleteMinFiles, o.DeleteRatio, o.TrashDays}, Watch: t.Watch,
		Schedule: t.Schedule, Excludes: t.Excludes, Enabled: t.Enabled}
	for _, mt := range t.MirrorTargets {
		d.MirrorTargets = append(d.MirrorTargets, mirrorTargetDTO{mt.EndpointID, mt.SubPath})
	}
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
	Name             string            `json:"name"`
	Mode             string            `json:"mode"` // 空按 backup
	SourceEndpointID string            `json:"sourceEndpointId"`
	SourcePath       string            `json:"sourcePath"`
	TargetRepoIDs    []string          `json:"targetRepoIds"`
	MirrorTargets    []mirrorTargetDTO `json:"mirrorTargets"`
	Mirror           *mirrorOptionsDTO `json:"mirror"`
	Watch            bool              `json:"watch"`
	Schedule         schedule.Spec     `json:"schedule"`
	Excludes         []string          `json:"excludes"`
	Retention        *retentionDTO     `json:"retention"`
	Enabled          bool              `json:"enabled"`
}

// cleanSub 规范化端点下的子路径：去掉首尾斜杠，消解 . 与 ..（不会越出端点根）。
func cleanSub(sub string) string {
	return strings.Trim(path.Clean("/"+sub), "/")
}

// location 是一个可比较的存储位置：同 key 下 path 互相包含即视为重叠。
// 本机路径（本机源与 local 端点）的 key 为 "local"，path 为绝对路径；
// 其它端点的 key 为 "ep:<ID>"，path 为 "/"+子路径。
type location struct{ key, path string }

func (a location) overlaps(b location) bool {
	if a.key != b.key {
		return false
	}
	within := func(parent, child string) bool {
		return parent == child || parent == "/" || strings.HasPrefix(child, parent+"/")
	}
	return within(a.path, b.path) || within(b.path, a.path)
}

// locate 返回端点 epID 下子路径 sub 的位置；端点不存在时返回 store.ErrNotFound。
func (s *Server) locate(ctx context.Context, epID, sub string) (location, error) {
	ep, err := s.d.Store.GetEndpoint(ctx, epID)
	if err != nil {
		return location{}, err
	}
	sub = cleanSub(sub)
	if ep.Kind == endpoint.KindLocal {
		return location{"local", filepath.ToSlash(filepath.Join(ep.Path, filepath.FromSlash(sub)))}, nil
	}
	return location{"ep:" + epID, "/" + sub}, nil
}

// buildTask 校验请求并转成 store.Task。冲突（409）：备份任务与其它备份任务同源（TaskSourceKey 相同）
// 且共享目标仓库；镜像任务的目标与其它镜像任务的目标重叠。id 为任务 ID（更新时排除自身）。
func (s *Server) buildTask(ctx context.Context, q taskReq, id string) (store.Task, error) {
	t := store.Task{ID: id, Name: strings.TrimSpace(q.Name), Schedule: q.Schedule, Excludes: q.Excludes, Enabled: q.Enabled,
		Watch: q.Watch, MirrorTargets: []store.MirrorTarget{}}
	if t.Name == "" {
		return t, badf("name is required")
	}
	switch q.Mode {
	case "", string(store.ModeBackup):
		t.Mode = store.ModeBackup
	case string(store.ModeMirror):
		t.Mode = store.ModeMirror
	default:
		return t, badf("mode must be \"backup\" or \"mirror\"")
	}

	// 源
	var srcLoc location
	if q.SourceEndpointID == "" {
		if !filepath.IsAbs(q.SourcePath) {
			return t, badf("sourcePath must be an absolute path")
		}
		t.SourcePath = filepath.Clean(q.SourcePath)
		srcLoc = location{"local", filepath.ToSlash(t.SourcePath)}
	} else {
		if q.Watch {
			return t, badf("watch is only supported for local sources")
		}
		t.SourceEndpointID = q.SourceEndpointID
		t.SourcePath = cleanSub(q.SourcePath)
		var err error
		if srcLoc, err = s.locate(ctx, q.SourceEndpointID, t.SourcePath); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return t, badf("source endpoint %q does not exist", q.SourceEndpointID)
			}
			return t, err
		}
	}
	if err := q.Schedule.Validate(); err != nil {
		return t, badf("schedule: %v", err)
	}
	if t.Excludes == nil {
		t.Excludes = []string{}
	}

	others, err := s.d.Store.ListTasks(ctx)
	if err != nil {
		return t, err
	}
	if t.Mode == store.ModeMirror {
		return t, s.buildMirror(ctx, q, &t, srcLoc, others)
	}
	return t, s.buildBackup(ctx, q, &t, others)
}

func (s *Server) buildBackup(ctx context.Context, q taskReq, t *store.Task, others []store.Task) error {
	if len(q.MirrorTargets) > 0 {
		return badf("mirrorTargets is only allowed for mirror tasks")
	}
	if len(q.TargetRepoIDs) == 0 {
		return badf("targetRepoIds must not be empty")
	}
	seen := map[string]bool{}
	for _, rid := range q.TargetRepoIDs {
		if seen[rid] {
			return badf("duplicate target repository %q", rid)
		}
		seen[rid] = true
		if _, err := s.d.Store.GetRepo(ctx, rid); err != nil {
			return badf("target repository %q does not exist", rid)
		}
	}
	t.TargetRepoIDs = q.TargetRepoIDs
	if rt := q.Retention; rt != nil {
		if rt.KeepLatest < 0 || rt.KeepDaily < 0 || rt.KeepWeekly < 0 || rt.KeepMonthly < 0 {
			return badf("retention values must not be negative")
		}
		t.Retention = &store.Retention{KeepLatest: rt.KeepLatest, KeepDaily: rt.KeepDaily, KeepWeekly: rt.KeepWeekly, KeepMonthly: rt.KeepMonthly}
	}
	key, err := backup.TaskSourceKey(ctx, s.d.Repos, *t)
	if err != nil {
		return err
	}
	for _, o := range others {
		if o.ID == t.ID || o.Mode == store.ModeMirror {
			continue
		}
		ok, err := backup.TaskSourceKey(ctx, s.d.Repos, o)
		if err != nil || ok != key { // 源端点已失效的任务无法比较，跳过
			continue
		}
		for _, rid := range o.TargetRepoIDs {
			if seen[rid] {
				return &conflict{"another task (" + o.Name + ") already backs up this source to the same repository"}
			}
		}
	}
	return nil
}

func (s *Server) buildMirror(ctx context.Context, q taskReq, t *store.Task, srcLoc location, others []store.Task) error {
	if len(q.TargetRepoIDs) > 0 {
		return badf("targetRepoIds is only allowed for backup tasks")
	}
	t.TargetRepoIDs = []string{}
	if len(q.MirrorTargets) == 0 {
		return badf("mirrorTargets must not be empty")
	}
	if o := q.Mirror; o != nil {
		if o.DeleteMinFiles < 0 {
			return badf("mirror.deleteMinFiles must not be negative")
		}
		if o.DeleteRatio < 0 || o.DeleteRatio > 1 {
			return badf("mirror.deleteRatio must be within (0, 1] (0 means default)")
		}
		if o.TrashDays < 0 || o.TrashDays > 3650 {
			return badf("mirror.trashDays must be within 0..3650")
		}
		t.Mirror = store.MirrorOptions{DeleteMinFiles: o.DeleteMinFiles, DeleteRatio: o.DeleteRatio, TrashDays: o.TrashDays}
	}

	repos, err := s.d.Store.ListRepos(ctx)
	if err != nil {
		return err
	}
	var locs []location
	for _, mt := range q.MirrorTargets {
		sub := cleanSub(mt.SubPath)
		loc, err := s.locate(ctx, mt.EndpointID, sub)
		if errors.Is(err, store.ErrNotFound) {
			return badf("mirror target endpoint %q does not exist", mt.EndpointID)
		}
		if err != nil {
			return err
		}
		for _, prev := range locs {
			if prev.overlaps(loc) {
				return badf("mirror targets overlap each other (%s)", loc.path)
			}
		}
		if loc.overlaps(srcLoc) {
			return badf("mirror target %s overlaps the source", loc.path)
		}
		for _, rp := range repos {
			rl, err := s.locate(ctx, rp.EndpointID, rp.SubPath)
			if err != nil {
				continue
			}
			if loc.overlaps(rl) {
				return badf("mirror target %s overlaps repository %q", loc.path, rp.Name)
			}
		}
		locs = append(locs, loc)
		t.MirrorTargets = append(t.MirrorTargets, store.MirrorTarget{EndpointID: mt.EndpointID, SubPath: sub})
	}
	t.Retention = nil // 镜像任务没有快照保留
	for _, o := range others {
		if o.ID == t.ID || o.Mode != store.ModeMirror {
			continue
		}
		for _, omt := range o.MirrorTargets {
			ol, err := s.locate(ctx, omt.EndpointID, omt.SubPath)
			if err != nil {
				continue
			}
			for _, l := range locs {
				if l.overlaps(ol) {
					return &conflict{"another mirror task (" + o.Name + ") already uses an overlapping target"}
				}
			}
		}
	}
	return nil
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

// confirmTask 确认被防护拦下的运行：触发一次跳过防护的运行（只对这一次有效）。
func (s *Server) confirmTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetTask(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Confirm(id)
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}
