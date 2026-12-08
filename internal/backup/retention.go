package backup

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"

	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/policy"

	"github.com/huanfeng/wind-filesync/internal/repomgr"
	"github.com/huanfeng/wind-filesync/internal/store"
)

// ApplyRetention 把来源 src 的源目录级保留策略设为 r，然后按生效策略删除过期快照，返回删除的快照数。
//
// 写法见 taskRetention。KeepLatest=0 表示"不按数量保留"。全部为 0 时 kopia 视为保留全部（EffectiveKeepLatest），不会清空。
func ApplyRetention(ctx context.Context, m *repomgr.Manager, repoID string, src snapshot.SourceInfo, r store.Retention) (deleted int, err error) {
	return withWriter(ctx, m, repoID, func(ctx context.Context, w repo.RepositoryWriter) (int, error) {
		if err := writeTaskRetention(ctx, w, src, &r); err != nil {
			return 0, err
		}
		return expire(ctx, w, src)
	})
}

// ApplyTaskRetention 在任务 t 对仓库 repoID 运行一次之后调用（无论运行结果如何，裁定 R9）。
//
// 先把任务的保留设置写成源目录级策略（见 taskRetention），再按生效策略清理。
// t.Retention 为 nil 时源目录级策略是显式永久保留，此时只会删除过期的未完成（检查点）快照。
func ApplyTaskRetention(ctx context.Context, m *repomgr.Manager, t store.Task, repoID string) (deleted int, err error) {
	abs, err := filepath.Abs(t.SourcePath)
	if err != nil {
		return 0, fmt.Errorf("retention: resolve source path: %w", err)
	}
	return withWriter(ctx, m, repoID, func(ctx context.Context, w repo.RepositoryWriter) (int, error) {
		src := SourceInfo(w.ClientOptions().Hostname, abs)
		if err := writeTaskRetention(ctx, w, src, t.Retention); err != nil {
			return 0, err
		}
		return expire(ctx, w, src)
	})
}

// taskRetention 返回任务保留设置对应的源目录级保留策略。
//
// r 为 nil 时返回显式永久保留，而不是清除源目录级设置：kopia 合并策略时总会叠加内置默认保留
// （latest10/daily7…），仓库全局策略若不是 wfs 写入的永久保留（kopia CLI 建的仓库、用户用 CLI
// 改过全局策略等），清除后 expire 会真的删除快照。
func taskRetention(r *store.Retention) policy.RetentionPolicy {
	if r == nil {
		return keepForeverRetention()
	}
	// 所有 Keep* 字段（包括 kopia 有而 store.Retention 没有的 KeepHourly/KeepAnnual）都显式写入，
	// 用户留 0 的字段写成显式 0：否则会继承全局策略的值。
	return policy.RetentionPolicy{
		KeepLatest:  optInt(r.KeepLatest),
		KeepHourly:  optInt(0),
		KeepDaily:   optInt(r.KeepDaily),
		KeepWeekly:  optInt(r.KeepWeekly),
		KeepMonthly: optInt(r.KeepMonthly),
		KeepAnnual:  optInt(0),
	}
}

// keepForeverRetention 是显式永久保留：KeepLatest=MaxInt32，其余 Keep* 显式为 0（同 repomgr.DefaultGlobalPolicy）。
func keepForeverRetention() policy.RetentionPolicy {
	return policy.RetentionPolicy{
		KeepLatest:  optInt(math.MaxInt32),
		KeepHourly:  optInt(0),
		KeepDaily:   optInt(0),
		KeepWeekly:  optInt(0),
		KeepMonthly: optInt(0),
		KeepAnnual:  optInt(0),
	}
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

// writeTaskRetention 把任务保留设置写入 src 的源目录级策略。
func writeTaskRetention(ctx context.Context, w repo.RepositoryWriter, src snapshot.SourceInfo, r *store.Retention) error {
	return setSourceRetention(ctx, w, src, taskRetention(r))
}

// setSourceRetention 只改写来源策略的保留部分，其余部分（可能由 kopia CLI 设置）原样保留。
// 保留部分已与 rp 相同时不写，避免每次运行都产生新的策略清单。
func setSourceRetention(ctx context.Context, w repo.RepositoryWriter, src snapshot.SourceInfo, rp policy.RetentionPolicy) error {
	p, found, err := sourcePolicy(ctx, w, src)
	if err != nil {
		return err
	}
	// IgnoreIdenticalSnapshots 不属于 wfs 管理的保留设置，沿用来源策略原值。
	rp.IgnoreIdenticalSnapshots = p.RetentionPolicy.IgnoreIdenticalSnapshots
	if found && retentionEqual(p.RetentionPolicy, rp) {
		return nil
	}
	p.RetentionPolicy = rp
	if err := policy.SetPolicy(ctx, w, src, p); err != nil {
		return fmt.Errorf("retention: set source policy: %w", err)
	}
	return nil
}

// retentionEqual 按值比较两个保留策略的 Keep* 字段（字段是指针，不能直接 ==）。
func retentionEqual(a, b policy.RetentionPolicy) bool {
	eq := func(x, y *policy.OptionalInt) bool {
		if x == nil || y == nil {
			return x == y
		}
		return *x == *y
	}
	return eq(a.KeepLatest, b.KeepLatest) && eq(a.KeepHourly, b.KeepHourly) && eq(a.KeepDaily, b.KeepDaily) &&
		eq(a.KeepWeekly, b.KeepWeekly) && eq(a.KeepMonthly, b.KeepMonthly) && eq(a.KeepAnnual, b.KeepAnnual)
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
