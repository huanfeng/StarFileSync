package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"

	"github.com/huanfeng/starfilesync/internal/backup"
	"github.com/huanfeng/starfilesync/internal/mirror"
	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/store"
)

// errCrashed 表示子进程没有给出结果就退出（崩溃、被系统或用户结束）。
var errCrashed = errors.New("工作进程意外退出")

// Client 为每次操作启动一个子进程。
type Client struct {
	Exe     string // starfilesync 可执行文件
	DataDir string
}

// Ops 返回在子进程中执行的实现，供 runner.UseOps。
func (c Client) Ops() runner.Ops {
	return runner.Ops{
		Backup: func(ctx context.Context, t store.Task, repoID string, opt backup.RunOptions, p func(backup.Progress)) backup.Result {
			m, err := c.run(ctx, request{Op: opBackup, Task: &t, RepoID: repoID, SkipGuard: opt.SkipGuard}, func(m message) {
				if m.BackupProgress != nil && p != nil {
					p(*m.BackupProgress)
				}
			})
			if err != nil || m.Backup == nil {
				return backup.Result{Status: failStatus(ctx), Err: orCrashed(err)}
			}
			m.Backup.Err = m.errOf()
			return *m.Backup
		},
		Mirror: func(ctx context.Context, t store.Task, mt store.MirrorTarget, skip bool, approved int64, p func(mirror.Progress)) mirror.Result {
			m, err := c.run(ctx, request{Op: opMirror, Task: &t, Target: &mt, SkipGuard: skip, Approved: approved}, func(m message) {
				if m.MirrorProgress != nil && p != nil {
					p(*m.MirrorProgress)
				}
			})
			if err != nil || m.Mirror == nil {
				err = orCrashed(err)
				return mirror.Result{Status: failStatus(ctx), Message: err.Error(), Err: err}
			}
			m.Mirror.Err = m.errOf()
			return *m.Mirror
		},
		Retain: func(ctx context.Context, t store.Task, repoID string) (int, error) {
			m, err := c.run(ctx, request{Op: opRetain, Task: &t, RepoID: repoID}, nil)
			if err != nil {
				return 0, err
			}
			return m.Deleted, m.errOf()
		},
		Maintain: func(ctx context.Context, repoID string) error {
			m, err := c.run(ctx, request{Op: opMaintain, RepoID: repoID}, nil)
			if err != nil {
				return err
			}
			return m.errOf()
		},
		Verify: func(ctx context.Context, repoID string) (backup.VerifyResult, error) {
			m, err := c.run(ctx, request{Op: opVerify, RepoID: repoID}, nil)
			if err != nil || m.Verify == nil {
				return backup.VerifyResult{}, orCrashed(err)
			}
			return *m.Verify, m.errOf()
		},
	}
}

func orCrashed(err error) error {
	if err == nil {
		return errCrashed
	}
	return err
}

// failStatus 是没有拿到结果时的状态。backup 与 mirror 的取值相同。
func failStatus(ctx context.Context) string {
	if ctx.Err() != nil {
		return backup.StatusCanceled
	}
	return backup.StatusFailed
}

// run 启动子进程执行 req 并返回最后一条结果。ctx 取消时通知子进程收尾，超过 cancelGrace 强制结束。
// 返回的错误表示没有得到结果；操作本身的错误在 message.Err 里。
func (c Client) run(ctx context.Context, req request, onMessage func(message)) (message, error) {
	if err := ctx.Err(); err != nil {
		return message{}, err
	}
	req.DataDir = c.DataDir
	b, err := json.Marshal(req)
	if err != nil {
		return message{}, fmt.Errorf("worker: %w", err)
	}

	cmd := exec.CommandContext(ctx, c.Exe, Command)
	cmd.Stderr = os.Stderr // 日志与崩溃堆栈进入引擎日志
	cmd.SysProcAttr = sysProcAttr()
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return message{}, fmt.Errorf("worker: %w", err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return message{}, fmt.Errorf("worker: %w", err)
	}
	cmd.Cancel = stdin.Close
	cmd.WaitDelay = cancelGrace
	if err := cmd.Start(); err != nil {
		return message{}, fmt.Errorf("启动工作进程失败: %w", err)
	}
	_, werr := stdin.Write(append(b, '\n'))

	var last message
	dec := json.NewDecoder(bufio.NewReader(stdout))
	for werr == nil {
		var m message
		if dec.Decode(&m) != nil {
			break
		}
		if m.Done {
			last = m
			break
		}
		if onMessage != nil {
			onMessage(m)
		}
	}
	stdin.Close() // 结果已到（或子进程已退出），让它结束
	err = cmd.Wait()
	if last.Done {
		return last, nil
	}
	if ctx.Err() != nil {
		return message{}, ctx.Err()
	}
	if err != nil {
		return message{}, fmt.Errorf("%w（%v）", errCrashed, err)
	}
	return message{}, errCrashed
}
