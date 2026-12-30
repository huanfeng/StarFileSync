package backup

import (
	"context"
	"errors"
	"fmt"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/maintenance"
	"github.com/kopia/kopia/snapshot/snapshotmaintenance"

	"github.com/huanfeng/starfilesync/internal/repomgr"
)

// Maintain 对仓库 repoID 执行一次 kopia 自动维护（ModeAuto，SafetyFull）。
//
// ModeAuto 由 kopia 自行判断快速/完整维护是否到期，未到期时几乎不做事；只有维护属主
// （创建仓库时设为 starfilesync@<节点名>）才会真正执行。调用方须保证同一仓库上没有正在进行的备份。
func Maintain(ctx context.Context, m *repomgr.Manager, repoID string) error {
	rep, err := m.Open(ctx, repoID)
	if err != nil {
		return fmt.Errorf("maintenance: %w", err)
	}
	defer rep.Close(ctx) //nolint:errcheck

	dr, ok := rep.(repo.DirectRepository)
	if !ok {
		return errors.New("maintenance: repository does not support direct access")
	}
	err = repo.DirectWriteSession(ctx, dr, repo.WriteSessionOptions{Purpose: "starfilesync:maintenance"},
		func(ctx context.Context, dw repo.DirectRepositoryWriter) error {
			return snapshotmaintenance.Run(ctx, dw, maintenance.ModeAuto, false, maintenance.SafetyFull)
		})
	if err != nil {
		return fmt.Errorf("maintenance: %w", err)
	}
	return nil
}
