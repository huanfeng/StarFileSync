package store

import (
	"context"
	"time"
)

// Run 是一次任务对某个仓库的执行记录。
// Status 取值："running" | "success" | "partial" | "failed" | "canceled" | "blocked"。
type Run struct {
	ID          int64      `json:"id"`
	TaskID      string     `json:"task_id"`
	RepoID      string     `json:"repo_id"`     // 目标 ID，含义由 TargetKind 决定
	TargetKind  string     `json:"target_kind"` // "repo" | "endpoint"
	Status      string     `json:"status"`
	StartedAt   time.Time  `json:"started_at"`
	FinishedAt  *time.Time `json:"finished_at"`
	Files       int64      `json:"files"`
	Bytes       int64      `json:"bytes"`
	ErrorCount  int64      `json:"error_count"`
	Message     string     `json:"message"`
	FailedPaths []string   `json:"failed_paths"`
	SnapshotID  string     `json:"snapshot_id"`
}

// StartRun 记录一次开始执行，返回运行 ID。
func (s *Store) StartRun(ctx context.Context, taskID, repoID string) (int64, error) {
	return s.StartRunTarget(ctx, taskID, "repo", repoID)
}

// StartRunTarget 记录一次针对指定目标（"repo" | "endpoint"）的开始执行。
func (s *Store) StartRunTarget(ctx context.Context, taskID, targetKind, targetID string) (int64, error) {
	res, err := s.db.ExecContext(ctx,
		`INSERT INTO runs(task_id, repo_id, target_kind, status, started_at) VALUES (?,?,?,?,?)`,
		taskID, targetID, targetKind, "running", ms(time.Now()))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FinishRun 写入运行结果（状态、统计、失败路径等）。
func (s *Store) FinishRun(ctx context.Context, r Run) error {
	var fin any
	if r.FinishedAt != nil {
		fin = ms(*r.FinishedAt)
	} else {
		fin = ms(time.Now())
	}
	res, err := s.db.ExecContext(ctx, `UPDATE runs SET status=?, finished_at=?, files=?, bytes=?,
		error_count=?, message=?, failed_paths=?, snapshot_id=? WHERE id=?`,
		r.Status, fin, r.Files, r.Bytes, r.ErrorCount, r.Message, toJSON(nonNil(r.FailedPaths)), r.SnapshotID, r.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

// ListRuns 按 started_at 降序列出运行记录；taskID 为空表示全部。
func (s *Store) ListRuns(ctx context.Context, taskID string, limit, offset int) ([]Run, error) {
	if limit <= 0 {
		limit = -1
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, task_id, repo_id, target_kind, status, started_at, finished_at,
		files, bytes, error_count, message, failed_paths, snapshot_id FROM runs
		WHERE (? = '' OR task_id = ?) ORDER BY started_at DESC, id DESC LIMIT ? OFFSET ?`,
		taskID, taskID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Run
	for rows.Next() {
		var r Run
		var started int64
		var fin *int64
		var failed string
		if err := rows.Scan(&r.ID, &r.TaskID, &r.RepoID, &r.TargetKind, &r.Status, &started, &fin,
			&r.Files, &r.Bytes, &r.ErrorCount, &r.Message, &failed, &r.SnapshotID); err != nil {
			return nil, err
		}
		r.StartedAt = fromMS(started)
		if fin != nil {
			t := fromMS(*fin)
			r.FinishedAt = &t
		}
		if err := fromJSON(failed, &r.FailedPaths); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// MarkStaleRunsFailed 启动时把残留的 running 记录改为 failed。
func (s *Store) MarkStaleRunsFailed(ctx context.Context) error {
	_, err := s.db.ExecContext(ctx,
		`UPDATE runs SET status='failed', message='interrupted', finished_at=? WHERE status='running'`,
		ms(time.Now()))
	return err
}

// PruneRuns 删除任务 taskID 中最新 keep 条之外的已结束运行记录（running 记录不删），返回删除条数。
// 排序同 ListRuns；走 idx_runs_task_started 索引，只涉及该任务的记录。
func (s *Store) PruneRuns(ctx context.Context, taskID string, keep int) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM runs WHERE task_id = ? AND status <> 'running'
		AND id NOT IN (SELECT id FROM runs WHERE task_id = ? ORDER BY started_at DESC, id DESC LIMIT ?)`,
		taskID, taskID, max(keep, 0))
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}
