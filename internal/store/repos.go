package store

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

// Repo 是一个 kopia 仓库（端点 + 子路径 + 密码）。Password 不会序列化进 JSON。
type Repo struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	EndpointID string    `json:"endpoint_id"`
	SubPath    string    `json:"sub_path"`
	Password   string    `json:"-"`
	Maintainer bool      `json:"maintainer"`
	CreatedAt  time.Time `json:"created_at"`
}

const repoCols = `id, name, endpoint_id, sub_path, password, maintainer, created_at`

func scanRepo(sc interface{ Scan(...any) error }) (Repo, error) {
	var r Repo
	var m int
	var created int64
	if err := sc.Scan(&r.ID, &r.Name, &r.EndpointID, &r.SubPath, &r.Password, &m, &created); err != nil {
		return r, err
	}
	r.Maintainer = m != 0
	r.CreatedAt = fromMS(created)
	return r, nil
}

// PutRepo 新增或更新仓库；CreatedAt 为零值时取当前时间（更新时保留原值）。
func (s *Store) PutRepo(ctx context.Context, r Repo) error {
	r.ID = newID(r.ID)
	if r.CreatedAt.IsZero() {
		r.CreatedAt = time.Now()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO repos(`+repoCols+`) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, endpoint_id=excluded.endpoint_id,
		sub_path=excluded.sub_path, password=excluded.password, maintainer=excluded.maintainer`,
		r.ID, r.Name, r.EndpointID, r.SubPath, r.Password, boolInt(r.Maintainer), ms(r.CreatedAt))
	return err
}

// GetRepo 读取仓库，不存在返回 ErrNotFound。
func (s *Store) GetRepo(ctx context.Context, id string) (Repo, error) {
	r, err := scanRepo(s.db.QueryRowContext(ctx, `SELECT `+repoCols+` FROM repos WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return r, ErrNotFound
	}
	return r, err
}

// ListRepos 列出所有仓库。
func (s *Store) ListRepos(ctx context.Context) ([]Repo, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+repoCols+` FROM repos ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Repo
	for rows.Next() {
		r, err := scanRepo(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// DeleteRepo 删除仓库；被任务引用时返回 ErrInUse。
func (s *Store) DeleteRepo(ctx context.Context, id string) error {
	tasks, err := s.ListTasks(ctx)
	if err != nil {
		return err
	}
	for _, t := range tasks {
		for _, rid := range t.TargetRepoIDs {
			if rid == id {
				return ErrInUse
			}
		}
	}
	return s.execDelete(ctx, `DELETE FROM repos WHERE id = ?`, id)
}
