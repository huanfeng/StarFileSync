package store

import (
	"context"
	"database/sql"
	"errors"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// NotifyChannel 是通知渠道。Kind: "feishu" | "webhook"；Mode: "every" | "throttle" | "digest"。
type NotifyChannel struct {
	ID              string `json:"id"`
	Name            string `json:"name"`
	Kind            string `json:"kind"`
	URL             string `json:"url"`
	Secret          string `json:"-"`
	Mode            string `json:"mode"`
	ThrottleMinutes int    `json:"throttleMinutes"`
	DigestAt        string `json:"digestAt"`
	NotifyRecovery  bool   `json:"notifyRecovery"`
	Enabled         bool   `json:"enabled"`
}

const notifyCols = `id, name, kind, url, secret, mode, throttle_minutes, digest_at, notify_recovery, enabled`

func scanNotify(sc interface{ Scan(...any) error }) (NotifyChannel, error) {
	var c NotifyChannel
	var rec, en int
	err := sc.Scan(&c.ID, &c.Name, &c.Kind, &c.URL, &c.Secret, &c.Mode, &c.ThrottleMinutes, &c.DigestAt, &rec, &en)
	c.NotifyRecovery = rec != 0
	c.Enabled = en != 0
	return c, err
}

// PutNotifyChannel 新增或更新渠道；Secret 为 "******" 时保留旧值。
func (s *Store) PutNotifyChannel(ctx context.Context, c NotifyChannel) error {
	c.ID = newID(c.ID)
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if c.Secret == endpoint.Mask {
		var old string
		err := tx.QueryRowContext(ctx, `SELECT secret FROM notify_channels WHERE id = ?`, c.ID).Scan(&old)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		c.Secret = old
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO notify_channels(`+notifyCols+`) VALUES (?,?,?,?,?,?,?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, kind=excluded.kind, url=excluded.url,
		secret=excluded.secret, mode=excluded.mode, throttle_minutes=excluded.throttle_minutes,
		digest_at=excluded.digest_at, notify_recovery=excluded.notify_recovery, enabled=excluded.enabled`,
		c.ID, c.Name, c.Kind, c.URL, c.Secret, c.Mode, c.ThrottleMinutes, c.DigestAt,
		boolInt(c.NotifyRecovery), boolInt(c.Enabled))
	if err != nil {
		return err
	}
	return tx.Commit()
}

// GetNotifyChannel 读取渠道，不存在返回 ErrNotFound。
func (s *Store) GetNotifyChannel(ctx context.Context, id string) (NotifyChannel, error) {
	c, err := scanNotify(s.db.QueryRowContext(ctx, `SELECT `+notifyCols+` FROM notify_channels WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// ListNotifyChannels 列出所有渠道。
func (s *Store) ListNotifyChannels(ctx context.Context) ([]NotifyChannel, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+notifyCols+` FROM notify_channels ORDER BY name, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NotifyChannel
	for rows.Next() {
		c, err := scanNotify(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DeleteNotifyChannel 删除渠道。
func (s *Store) DeleteNotifyChannel(ctx context.Context, id string) error {
	return s.execDelete(ctx, `DELETE FROM notify_channels WHERE id = ?`, id)
}
