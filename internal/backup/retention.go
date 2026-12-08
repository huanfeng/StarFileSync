package backup

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/policy"

	"github.com/huanfeng/wind-filesync/internal/repomgr"
	"github.com/huanfeng/wind-filesync/internal/store"
)

// ApplyRetention 把来源 src 的源目录级保留策略设为 r，然后按生效策略删除过期快照，返回删除的快照数。
//
// r 中所有 Keep* 字段（包括 kopia 有而 store.Retention 没有的 KeepHourly/KeepAnnual）都显式写入，
// 用户留 0 的字段写成显式 0：否则会继承全局策略的 KeepLatest=MaxInt32（永久保留），保留策略形同虚设。
// KeepLatest=0 表示"不按数量保留"。全部为 0 时 kopia 视为保留全部（EffectiveKeepLatest），不会清空。
func ApplyRetention(ctx context.Context, m *repomgr.Manager, repoID string, src snapshot.SourceInfo, r store.Retention) (deleted int, err error) {
	return withWriter(ctx, m, repoID, func(ctx context.Context, w repo.RepositoryWriter) (int, error) {
		if err := setSourceRetention(ctx, w, src, r); err != nil {
			return 0, err
		}
		return expire(ctx, w, src)
	})
}

// ApplyTaskRetention 在任务 t 对仓库 repoID 运行一次之后调用（无论运行结果如何，裁定 R9）。
//
// t.Retention 非 nil 时等同 ApplyRetention。为 nil 时清除此前写入的源目录级保留设置，
// 然后按生效策略（全局永久保留）清理：此时只会删除过期的未完成（检查点）快照，与 kopia CLI 一致。
func ApplyTaskRetention(ctx context.Context, m *repomgr.Manager, t store.Task, repoID string) (deleted int, err error) {
	abs, err := filepath.Abs(t.SourcePath)
	if err != nil {
		return 0, fmt.Errorf("retention: resolve source path: %w", err)
	}
	return withWriter(ctx, m, repoID, func(ctx context.Context, w repo.RepositoryWriter) (int, error) {
		src := SourceInfo(w.ClientOptions().Hostname, abs)
		if t.Retention != nil {
			if err := setSourceRetention(ctx, w, src, *t.Retention); err != nil {
				return 0, err
			}
		} else if err := clearSourceRetention(ctx, w, src); err != nil {
			return 0, err
		}
		return expire(ctx, w, src)
	})
}

// withWriter 打开仓库并在一个写会话中执行 fn。
func withWriter(ctx context.Context, m *repomgr.Manager, repoID string, fn func(context.Context, repo.RepositoryWriter) (int, error)) (int, error) {
	rep, err := m.Open(ctx, repoID)
	if err != nil {
		return 0, fmt.Errorf("retention: %w", err)
	}
	defer rep.Close(ctx) //nolint:errcheck

	var n int
	err = repo.WriteSession(ctx, rep, repo.WriteSessionOptions{Purpose: "wfs:retention"},
		func(ctx context.Context, w repo.RepositoryWriter) error {
			var err error
			n, err = fn(ctx, w)
			return err
		})
	return n, err
}

// sourcePolicy 返回来源已定义的策略（没有时返回空策略）。
func sourcePolicy(ctx context.Context, w repo.RepositoryWriter, src snapshot.SourceInfo) (*policy.Policy, bool, error) {
	p, err := policy.GetDefinedPolicy(ctx, w, src)
	switch {
	case err == nil:
		return p, true, nil
	case errors.Is(err, policy.ErrPolicyNotFound):
		return &policy.Policy{}, false, nil
	default:
		return nil, false, fmt.Errorf("retention: load source policy: %w", err)
	}
}

// setSourceRetention 只改写来源策略的保留部分，其余部分（可能由 kopia CLI 设置）原样保留。
func setSourceRetention(ctx context.Context, w repo.RepositoryWriter, src snapshot.SourceInfo, r store.Retention) error {
	p, _, err := sourcePolicy(ctx, w, src)
	if err != nil {
		return err
	}
	p.RetentionPolicy = policy.RetentionPolicy{
		KeepLatest:  optInt(r.KeepLatest),
		KeepHourly:  optInt(0),
		KeepDaily:   optInt(r.KeepDaily),
		KeepWeekly:  optInt(r.KeepWeekly),
		KeepMonthly: optInt(r.KeepMonthly),
		KeepAnnual:  optInt(0),
	}
	if err := policy.SetPolicy(ctx, w, src, p); err != nil {
		return fmt.Errorf("retention: set source policy: %w", err)
	}
	return nil
}

// clearSourceRetention 清除来源策略的保留部分；清除后策略为空则删除整条来源策略。
func clearSourceRetention(ctx context.Context, w repo.RepositoryWriter, src snapshot.SourceInfo) error {
	p, found, err := sourcePolicy(ctx, w, src)
	if err != nil || !found || p.RetentionPolicy == (policy.RetentionPolicy{}) {
		return err
	}
	p.RetentionPolicy = policy.RetentionPolicy{}
	if p.String() == (&policy.Policy{}).String() {
		if err := policy.RemovePolicy(ctx, w, src); err != nil {
			return fmt.Errorf("retention: remove source policy: %w", err)
		}
		return nil
	}
	if err := policy.SetPolicy(ctx, w, src, p); err != nil {
		return fmt.Errorf("retention: set source policy: %w", err)
	}
	return nil
}

// expire 按生效策略删除 src 的过期快照，返回删除数量。
func expire(ctx context.Context, w repo.RepositoryWriter, src snapshot.SourceInfo) (int, error) {
	ids, err := policy.ApplyRetentionPolicy(ctx, w, src, true)
	if err != nil {
		return len(ids), fmt.Errorf("retention: apply: %w", err)
	}
	return len(ids), nil
}

func optInt(v int) *policy.OptionalInt {
	o := policy.OptionalInt(v)
	return &o
}
