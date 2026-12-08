package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

func scanEndpoint(sc interface{ Scan(...any) error }) (endpoint.Endpoint, error) {
	var e endpoint.Endpoint
	var kind, params, secrets string
	if err := sc.Scan(&e.ID, &e.Name, &kind, &e.Path, &params, &secrets); err != nil {
		return e, err
	}
	e.Kind = endpoint.Kind(kind)
	if err := fromJSON(params, &e.Params); err != nil {
		return e, err
	}
	if err := fromJSON(secrets, &e.Secrets); err != nil {
		return e, err
	}
	return e, nil
}

const endpointCols = `id, name, kind, path, params, secrets`

// PutEndpoint 新增或更新端点。Secrets 中值为 "******" 的键保留旧值。
func (s *Store) PutEndpoint(ctx context.Context, e endpoint.Endpoint) error {
	e.ID = newID(e.ID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	secrets := make(map[string]string, len(e.Secrets))
	var old map[string]string
	for k, v := range e.Secrets {
		if v != endpoint.Mask {
			secrets[k] = v
			continue
		}
		if old == nil {
			var js string
			err := tx.QueryRowContext(ctx, `SELECT secrets FROM endpoints WHERE id = ?`, e.ID).Scan(&js)
			if err != nil && !errors.Is(err, sql.ErrNoRows) {
				return err
			}
			old = map[string]string{}
			if err == nil {
				if err := fromJSON(js, &old); err != nil {
					return err
				}
			}
		}
		if ov, ok := old[k]; ok {
			secrets[k] = ov
		}
	}
	if e.Params == nil {
		e.Params = map[string]string{}
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO endpoints(`+endpointCols+`) VALUES (?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, kind=excluded.kind, path=excluded.path,
		params=excluded.params, secrets=excluded.secrets`,
		e.ID, e.Name, string(e.Kind), e.Path, toJSON(e.Params), toJSON(secrets))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// GetEndpoint 读取端点，不存在返回 ErrNotFound。
func (s *Store) GetEndpoint(ctx context.Context, id string) (endpoint.Endpoint, error) {
	e, err := scanEndpoint(s.db.QueryRowContext(ctx, `SELECT `+endpointCols+` FROM endpoints WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return e, ErrNotFound
	}
	return e, err
}

// ListEndpoints 列出所有端点。
func (s *Store) ListEndpoints(ctx context.Context) ([]endpoint.Endpoint, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+endpointCols+` FROM endpoints ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []endpoint.Endpoint
	for rows.Next() {
		e, err := scanEndpoint(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// DeleteEndpoint 删除端点；被仓库、任务来源或镜像目标引用时返回 ErrInUse。
// 检查与删除在同一事务内。
func (s *Store) DeleteEndpoint(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var n int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM repos WHERE endpoint_id = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return ErrInUse
	}
	rows, err := tx.QueryContext(ctx, `SELECT source_endpoint_id, mirror_targets FROM tasks`)
	if err != nil {
		return err
	}
	inUse := false
	for rows.Next() {
		var src, mt string
		if err := rows.Scan(&src, &mt); err != nil {
			rows.Close()
			return err
		}
		var targets []MirrorTarget
		if err := fromJSON(mt, &targets); err != nil {
			rows.Close()
			return err
		}
		if src == id {
			inUse = true
		}
		for _, t := range targets {
			if t.EndpointID == id {
				inUse = true
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if inUse {
		return ErrInUse
	}
	res, err := tx.ExecContext(ctx, `DELETE FROM endpoints WHERE id = ?`, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return tx.Commit()
}
