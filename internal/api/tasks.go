package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/google/uuid"

	"github.com/huanfeng/starfilesync/internal/backup"
	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/schedule"
	"github.com/huanfeng/starfilesync/internal/store"
)

type retentionDTO struct {
	KeepLatest  int `json:"keepLatest"`
	KeepHourly  int `json:"keepHourly"`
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
	ChangeRatio    float64 `json:"changeRatio"`
	TrashDays      int     `json:"trashDays"`
}

type taskDTO struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Mode             string            `json:"mode"`
	SourceEndpointID string            `json:"sourceEndpointId"`
	SourcePath       string            `json:"sourcePath"`
	SourcePaths      []string          `json:"sourcePaths"` // 非空为多源任务（本机目录或文件），此时 sourcePath 为空
	TargetRepoIDs    []string          `json:"targetRepoIds"`
	MirrorTargets    []mirrorTargetDTO `json:"mirrorTargets"`
	Mirror           mirrorOptionsDTO  `json:"mirror"` // 已补默认值（50 / 0.1 / 0.3）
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
		SourcePaths:   append([]string{}, t.SourcePaths...),
		TargetRepoIDs: t.TargetRepoIDs, MirrorTargets: make([]mirrorTargetDTO, 0, len(t.MirrorTargets)),
		Mirror: mirrorOptionsDTO{o.DeleteMinFiles, o.DeleteRatio, o.ChangeRatio, o.TrashDays}, Watch: t.Watch,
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
		d.Retention = &retentionDTO{t.Retention.KeepLatest, t.Retention.KeepHourly, t.Retention.KeepDaily, t.Retention.KeepWeekly, t.Retention.KeepMonthly}
	}
	return d
}

type taskReq struct {
	Name             string            `json:"name"`
	Mode             string            `json:"mode"` // 空按 backup
	SourceEndpointID string            `json:"sourceEndpointId"`
	SourcePath       string            `json:"sourcePath"`
	SourcePaths      []string          `json:"sourcePaths"` // 非空为多源任务（本机目录或文件），此时 sourcePath 为空
	TargetRepoIDs    []string          `json:"targetRepoIds"`
	MirrorTargets    []mirrorTargetDTO `json:"mirrorTargets"`
	Mirror           *mirrorOptionsDTO `json:"mirror"`
	Watch            bool              `json:"watch"`
	Schedule         schedule.Spec     `json:"schedule"`
	Excludes         []string          `json:"excludes"`
	Retention        *retentionDTO     `json:"retention"`
	Enabled          bool              `json:"enabled"`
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
	if len(q.SourcePaths) > 0 {
		if err := buildMultiSource(q, &t); err != nil {
			return t, err
		}
	} else if q.SourceEndpointID == "" {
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
		err = s.buildMirror(ctx, q, &t, srcLoc, others)
	} else {
		err = s.buildBackup(ctx, q, &t, others)
	}
	if err != nil {
		return t, err
	}
	return t, s.checkMirrorVsSources(ctx, t, s.sourceLocations(ctx, t), others)
}

// buildMultiSource 校验多源任务的来源列表：只支持备份模式的本机路径，来源之间不能重复或互相包含。
func buildMultiSource(q taskReq, t *store.Task) error {
	switch {
	case t.Mode != store.ModeBackup:
		return badf("sourcePaths is only allowed for backup tasks")
	case q.SourcePath != "" || q.SourceEndpointID != "":
		return badf("sourcePaths cannot be combined with sourcePath or sourceEndpointId")
	case q.Watch:
		return badf("watch is not supported with sourcePaths")
	}
	var locs []location
	for _, p := range q.SourcePaths {
		if !filepath.IsAbs(p) {
			return badf("sourcePaths: %q must be an absolute path", p)
		}
		p = filepath.Clean(p)
		if len(backup.SourceSegments(p)) == 0 {
			return badf("sourcePaths: %q cannot be used here, use sourcePath instead", p)
		}
		loc := localLocation(p)
		if runtime.GOOS == "windows" {
			loc.path = strings.ToLower(loc.path)
		}
		for i, prev := range locs {
			if prev.overlaps(loc) {
				return badf("sourcePaths: %q overlaps %q", p, t.SourcePaths[i])
			}
		}
		locs = append(locs, loc)
		t.SourcePaths = append(t.SourcePaths, p)
	}
	return nil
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
		if rt.KeepLatest < 0 || rt.KeepHourly < 0 || rt.KeepDaily < 0 || rt.KeepWeekly < 0 || rt.KeepMonthly < 0 {
			return badf("retention values must not be negative")
		}
		t.Retention = &store.Retention{KeepLatest: rt.KeepLatest, KeepHourly: rt.KeepHourly, KeepDaily: rt.KeepDaily, KeepWeekly: rt.KeepWeekly, KeepMonthly: rt.KeepMonthly}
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
		if o.ChangeRatio < 0 || o.ChangeRatio > 1 {
			return badf("mirror.changeRatio must be within (0, 1] (0 means default)")
		}
		if o.TrashDays < 0 || o.TrashDays > 3650 {
			return badf("mirror.trashDays must be within 0..3650")
		}
		t.Mirror = store.MirrorOptions{DeleteMinFiles: o.DeleteMinFiles, DeleteRatio: o.DeleteRatio, ChangeRatio: o.ChangeRatio, TrashDays: o.TrashDays}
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
	s.d.Runner.ClearBlocked(id) // 配置变了，旧的拦截与待确认不再适用
	s.d.Runner.Reload()
	writeJSON(w, 200, toTaskDTO(t))
}

func (s *Server) deleteTask(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteTask(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.ClearBlocked(r.PathValue("id"))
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

// confirmTask 确认被防护拦下的运行：只对当时被拦的目标触发一次跳过防护的运行（只对这一次有效；
// 镜像目标的删除数有上限）。任务当前没有被拦的运行时返回 409。
func (s *Server) confirmTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetTask(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Runner.Confirm(id); errors.Is(err, runner.ErrNothingToConfirm) {
		writeErr(w, &conflict{"任务当前没有待确认的操作"})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// cancelTask 停止任务当前的这一次运行（并丢弃运行中合并的待运行触发）；任务当前没有运行时返回 409。
func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if _, err := s.d.Store.GetTask(r.Context(), id); err != nil {
		writeErr(w, err)
		return
	}
	if !s.d.Runner.CancelRun(id) {
		writeErr(w, &conflict{"任务当前没有运行"})
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// runAllTasks 对所有已启用任务各触发一次运行（不受全局暂停影响）。
func (s *Server) runAllTasks(w http.ResponseWriter, r *http.Request) {
	tasks, err := s.d.Store.ListTasks(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	n := 0
	for _, t := range tasks {
		if t.Enabled {
			s.d.Runner.Trigger(t.ID)
			n++
		}
	}
	writeJSON(w, http.StatusAccepted, map[string]any{"ok": true, "count": n})
}
