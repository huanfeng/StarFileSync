package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/huanfeng/starfilesync/internal/schedule"
)

// Retention 是快照保留策略；任务的 Retention 为 nil 表示永久保留。
type Retention struct {
	KeepLatest  int `json:"keep_latest"`
	KeepHourly  int `json:"keep_hourly"`
	KeepDaily   int `json:"keep_daily"`
	KeepWeekly  int `json:"keep_weekly"`
	KeepMonthly int `json:"keep_monthly"`
}

// Mode 是任务模式。
type Mode string

const (
	ModeBackup Mode = "backup"
	ModeMirror Mode = "mirror"
)

// MirrorTarget 是镜像目标：端点加子路径。
type MirrorTarget struct {
	EndpointID string `json:"endpointId"`
	SubPath    string `json:"subPath"`
}

// MirrorOptions 是镜像防灾选项；零值字段由 WithDefaults 补默认。
type MirrorOptions struct {
	DeleteMinFiles int     `json:"deleteMinFiles"`
	DeleteRatio    float64 `json:"deleteRatio"`
	// ChangeRatio 是改写防护比例：内容将被替换的文件数 > DeleteMinFiles 且 > 此比例 × 目标文件数时拦截；1 = 关闭。
	ChangeRatio float64 `json:"changeRatio"`
	TrashDays   int     `json:"trashDays"` // 0 = 关闭回收站
}

// WithDefaults 返回补全默认值（50 / 0.10 / 0.30）后的副本。
func (o MirrorOptions) WithDefaults() MirrorOptions {
	if o.DeleteMinFiles == 0 {
		o.DeleteMinFiles = 50
	}
	if o.DeleteRatio == 0 {
		o.DeleteRatio = 0.10
	}
	if o.ChangeRatio == 0 {
		o.ChangeRatio = 0.30
	}
	return o
}

// Task 是一个备份或镜像任务。
type Task struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	SourcePath string `json:"source_path"`
	// SourcePaths 非空时为多源任务：若干本机目录或文件备份进同一份快照，此时 SourcePath 与
	// SourceEndpointID 为空。只用于备份模式。
	SourcePaths   []string      `json:"source_paths"`
	TargetRepoIDs []string      `json:"target_repo_ids"`
	Schedule      schedule.Spec `json:"schedule"`
	Excludes      []string      `json:"excludes"` // gitignore 风格
	Retention     *Retention    `json:"retention"`
	Enabled       bool          `json:"enabled"`

	Mode Mode `json:"mode"` // 空按 backup
	// SourceEndpointID 为空表示本机路径 SourcePath；非空时 SourcePath 是该端点下的子路径。
	SourceEndpointID string         `json:"source_endpoint_id"`
	MirrorTargets    []MirrorTarget `json:"mirror_targets"`
	Mirror           MirrorOptions  `json:"mirror"`
	Watch            bool           `json:"watch"`
}

const taskCols = `id, name, source_path, target_repo_ids, schedule, excludes, retention, enabled,
	mode, source_endpoint_id, mirror_targets, mirror_options, watch, source_paths`

func scanTask(sc interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var targets, sched, excl, ret, mode, mt, mo, sps string
	var en, watch int
	if err := sc.Scan(&t.ID, &t.Name, &t.SourcePath, &targets, &sched, &excl, &ret, &en,
		&mode, &t.SourceEndpointID, &mt, &mo, &watch, &sps); err != nil {
		return t, err
	}
	t.Enabled = en != 0
	t.Watch = watch != 0
	t.Mode = Mode(mode)
	if t.Mode == "" {
		t.Mode = ModeBackup
	}
	if err := fromJSON(sps, &t.SourcePaths); err != nil {
		return t, err
	}
	if len(t.SourcePaths) == 0 {
		t.SourcePaths = nil // 与未设置等价
	}
	if err := fromJSON(mt, &t.MirrorTargets); err != nil {
		return t, err
	}
	if err := fromJSON(mo, &t.Mirror); err != nil {
		return t, err
	}
	if err := fromJSON(targets, &t.TargetRepoIDs); err != nil {
		return t, err
	}
	if err := fromJSON(sched, &t.Schedule); err != nil {
		return t, err
	}
	if err := fromJSON(excl, &t.Excludes); err != nil {
		return t, err
	}
	if err := fromJSON(ret, &t.Retention); err != nil {
		return t, err
	}
	return t, nil
}

// PutTask 新增或更新任务。
func (s *Store) PutTask(ctx context.Context, t Task) error {
	t.ID = newID(t.ID)
	if t.Mode == "" {
		t.Mode = ModeBackup
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO tasks(`+taskCols+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, source_path=excluded.source_path,
		target_repo_ids=excluded.target_repo_ids, schedule=excluded.schedule,
		excludes=excluded.excludes, retention=excluded.retention, enabled=excluded.enabled,
		mode=excluded.mode, source_endpoint_id=excluded.source_endpoint_id,
		mirror_targets=excluded.mirror_targets, mirror_options=excluded.mirror_options, watch=excluded.watch,
		source_paths=excluded.source_paths`,
		t.ID, t.Name, t.SourcePath, toJSON(t.TargetRepoIDs), toJSON(t.Schedule),
		toJSON(t.Excludes), toJSON(t.Retention), boolInt(t.Enabled),
		string(t.Mode), t.SourceEndpointID, toJSON(nonNilTargets(t.MirrorTargets)), toJSON(t.Mirror), boolInt(t.Watch), toJSON(append([]string{}, t.SourcePaths...)))
	return err
}

// GetTask 读取任务，不存在返回 ErrNotFound。
func (s *Store) GetTask(ctx context.Context, id string) (Task, error) {
	t, err := scanTask(s.db.QueryRowContext(ctx, `SELECT `+taskCols+` FROM tasks WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return t, ErrNotFound
	}
	return t, err
}

// ListTasks 列出所有任务。
func (s *Store) ListTasks(ctx context.Context) ([]Task, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+taskCols+` FROM tasks ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// DeleteTask 删除任务。
func (s *Store) DeleteTask(ctx context.Context, id string) error {
	return s.execDelete(ctx, `DELETE FROM tasks WHERE id = ?`, id)
}

func nonNilTargets(m []MirrorTarget) []MirrorTarget {
	if m == nil {
		return []MirrorTarget{}
	}
	return m
}
