package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/huanfeng/starfilesync/internal/backup"
	"github.com/huanfeng/starfilesync/internal/store"
)

// ErrVerifyRunning 表示该仓库已有一次校验在排队或进行中。
var ErrVerifyRunning = errors.New("runner: verify already running")

// VerifyRecord 是仓库最近一次完整性校验的结果（保存在 settings 中）。
type VerifyRecord struct {
	At      time.Time `json:"at"`
	OK      bool      `json:"ok"`
	Message string    `json:"message"`
}

func verifyKey(repoID string) string { return "verify:" + repoID }

// LastVerify 返回仓库最近一次校验结果；从未校验过时返回 nil。
func (r *Runner) LastVerify(ctx context.Context, repoID string) *VerifyRecord {
	s, err := r.st.GetSetting(ctx, verifyKey(repoID))
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			slog.Warn("runner: load verify record", "repo", repoID, "err", err)
		}
		return nil
	}
	var rec VerifyRecord
	if s == "" || json.Unmarshal([]byte(s), &rec) != nil {
		return nil
	}
	return &rec
}

// verifyDue 报告仓库是否该做定期校验：从未校验过、上次没有通过（随每天的维护重试），或距上次超过 verifyInterval。
func (r *Runner) verifyDue(ctx context.Context, repoID string) bool {
	if ctx.Err() != nil {
		return false
	}
	last := r.LastVerify(ctx, repoID)
	return last == nil || !last.OK || r.now().Sub(last.At) >= verifyInterval
}

// VerifyRepo 立即在后台校验仓库；已有维护或校验在进行时返回 ErrVerifyRunning。
func (r *Runner) VerifyRepo(repoID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx == nil || r.stopped || r.ctx.Err() != nil {
		return errors.New("runner: not running")
	}
	if r.maintRunning[repoID] {
		return ErrVerifyRunning
	}
	r.maintRunning[repoID] = true
	ctx := r.ctx
	r.wg.Add(1)
	go func() {
		defer r.wg.Done()
		r.runVerify(ctx, repoID)
		r.mu.Lock()
		delete(r.maintRunning, repoID)
		r.mu.Unlock()
	}()
	return nil
}

// Verifying 报告仓库是否正在（或排队等待）维护、校验。
func (r *Runner) Verifying(repoID string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.maintRunning[repoID]
}

// runVerify 在持有仓库锁的情况下校验一次，保存结果并发布事件。没有快照的仓库不记录。
func (r *Runner) runVerify(ctx context.Context, repoID string) {
	lock := r.repoLock(repoID)
	if lock.lock(ctx) != nil {
		return
	}
	started := time.Now()
	res, err := r.verify(ctx, repoID)
	lock.unlock()
	if ctx.Err() != nil || (err == nil && res.Snapshots == 0 && len(res.Errors) == 0) {
		return
	}

	rec := VerifyRecord{At: r.now(), OK: err == nil && len(res.Errors) == 0}
	switch {
	case err != nil:
		rec.Message = "校验没有完成：" + err.Error()
	case !rec.OK:
		rec.Message = fmt.Sprintf("发现 %d 处错误，例如 %s", len(res.Errors), res.Errors[0])
	default:
		rec.Message = fmt.Sprintf("%d 个版本、%d 个对象，完整读取 %d 个文件，未发现错误", res.Snapshots, res.Files, res.ReadFiles)
	}
	if !rec.OK {
		slog.Error("runner: verify", "repo", repoID, "message", rec.Message, "errors", strings.Join(res.Errors, "; "))
	}

	prevStatus := ""
	if prev := r.LastVerify(ctx, repoID); prev != nil {
		prevStatus = verifyStatus(prev.OK)
	}
	b, _ := json.Marshal(rec)
	if err := r.st.SetSetting(context.WithoutCancel(ctx), verifyKey(repoID), string(b)); err != nil {
		slog.Error("runner: save verify record", "repo", repoID, "err", err)
	}
	name := r.targetName(ctx, target{kind: TargetRepo, id: repoID})
	fin := time.Now()
	r.publish(Event{Task: store.Task{Name: name}, TargetKind: TargetRepo, TargetID: repoID, TargetName: name, Verify: true,
		PrevStatus: prevStatus, Run: store.Run{RepoID: repoID, TargetKind: TargetRepo, Status: verifyStatus(rec.OK),
			StartedAt: started, FinishedAt: &fin, Message: rec.Message, Files: res.Files, Bytes: res.ReadBytes,
			ErrorCount: int64(len(res.Errors))}})
}

func verifyStatus(ok bool) string {
	if ok {
		return backup.StatusSuccess
	}
	return backup.StatusFailed
}
