// Package worker 把备份、镜像、维护、校验放到临时子进程执行：跑完即退出，占用的内存全部还给系统，
// 崩溃也不影响常驻进程的界面与调度。
//
// 协议：父进程启动 `starfilesync worker`，在 stdin 写一行 JSON 请求并保持打开；子进程在 stdout
// 逐行写 JSON 消息（若干进度，最后一条结果）。父进程关闭 stdin 表示取消；父进程意外退出时 stdin
// 同样会关闭，子进程不会残留。凭据不经过协议：子进程自己从数据目录读取。
package worker

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"

	"github.com/huanfeng/starfilesync/internal/backup"
	"github.com/huanfeng/starfilesync/internal/blobstore"
	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/mirror"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/store"
)

// Command 是子进程的命令行参数（内部使用）。
const Command = "worker"

// cancelGrace 是取消后等待收尾（刷出已上传内容）的最长时间，超过则强制结束。
// 父子两侧都用它：父进程已经不在时，子进程也不会因为网络卡死而一直残留。
var cancelGrace = 2 * time.Minute

type op string

const (
	opBackup   op = "backup"
	opMirror   op = "mirror"
	opRetain   op = "retain"
	opMaintain op = "maintain"
	opVerify   op = "verify"
)

type request struct {
	Op        op                  `json:"op"`
	DataDir   string              `json:"dataDir"`
	Task      *store.Task         `json:"task,omitempty"`
	RepoID    string              `json:"repoId,omitempty"`
	Target    *store.MirrorTarget `json:"target,omitempty"`
	SkipGuard bool                `json:"skipGuard,omitempty"`
	Approved  int64               `json:"approved,omitempty"`
}

// message 是子进程的一条输出。Done 为 true 的是最后一条。
// 各结果类型里的 Err 是接口、无法经 JSON 往返，单独放在 Err 字段。
type message struct {
	BackupProgress *backup.Progress     `json:"backupProgress,omitempty"`
	MirrorProgress *mirror.Progress     `json:"mirrorProgress,omitempty"`
	Done           bool                 `json:"done,omitempty"`
	Backup         *backup.Result       `json:"backup,omitempty"`
	Mirror         *mirror.Result       `json:"mirror,omitempty"`
	Verify         *backup.VerifyResult `json:"verify,omitempty"`
	Deleted        int                  `json:"deleted,omitempty"`
	Err            string               `json:"err,omitempty"`
}

// Main 是子进程入口，返回退出码。
func Main() int {
	// 终端 Ctrl-C 与 systemd 停止服务会把信号发给整个进程组；取消统一由父进程关闭 stdin 触发，
	// 否则子进程会抢先被杀，来不及刷出已上传的内容。
	signal.Ignore(os.Interrupt, syscall.SIGTERM)
	out := os.Stdout
	os.Stdout = os.Stderr // 依赖库若误写标准输出，不能破坏协议
	if err := serve(os.Stdin, out); err != nil {
		fmt.Fprintln(os.Stderr, "worker:", err)
		return 1
	}
	return 0
}

func serve(in io.Reader, out io.Writer) error {
	br := bufio.NewReader(in)
	line, err := br.ReadBytes('\n')
	if err != nil {
		return fmt.Errorf("read request: %w", err)
	}
	var req request
	if err := json.Unmarshal(line, &req); err != nil {
		return fmt.Errorf("parse request: %w", err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		_, _ = io.Copy(io.Discard, br) // 直到父进程关闭 stdin
		cancel()
		time.Sleep(cancelGrace)
		slog.Error("worker: 取消后仍未结束，强制退出", "op", req.Op)
		os.Exit(1)
	}()

	var mu sync.Mutex
	enc := json.NewEncoder(out)
	send := func(m message) error {
		mu.Lock()
		defer mu.Unlock()
		return enc.Encode(m)
	}

	st, err := store.Open(config.Config{DataDir: req.DataDir}.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()
	blobstore.Register(st.GetEndpoint)
	mirror.InstallErrorCapture()
	res, err := execute(ctx, runner.LocalOps(repomgr.New(config.Config{DataDir: req.DataDir}, st), nil), req, send)
	if err != nil {
		return err
	}
	res.Done = true
	return send(res)
}

func execute(ctx context.Context, ops runner.Ops, req request, send func(message) error) (message, error) {
	needTask := req.Op == opBackup || req.Op == opMirror || req.Op == opRetain
	if needTask && req.Task == nil || req.Op == opMirror && req.Target == nil {
		return message{}, fmt.Errorf("incomplete %q request", req.Op)
	}
	var m message
	var err error
	switch req.Op {
	case opBackup:
		r := ops.Backup(ctx, *req.Task, req.RepoID, backup.RunOptions{SkipGuard: req.SkipGuard}, func(p backup.Progress) {
			_ = send(message{BackupProgress: &p})
		})
		err, r.Err = r.Err, nil
		m.Backup = &r
	case opMirror:
		r := ops.Mirror(ctx, *req.Task, *req.Target, req.SkipGuard, req.Approved, func(p mirror.Progress) {
			_ = send(message{MirrorProgress: &p})
		})
		err, r.Err = r.Err, nil
		m.Mirror = &r
	case opRetain:
		m.Deleted, err = ops.Retain(ctx, *req.Task, req.RepoID)
	case opMaintain:
		err = ops.Maintain(ctx, req.RepoID)
	case opVerify:
		var r backup.VerifyResult
		r, err = ops.Verify(ctx, req.RepoID)
		m.Verify = &r
	default:
		return m, fmt.Errorf("unknown op %q", req.Op)
	}
	if err != nil {
		m.Err = err.Error()
	}
	return m, nil
}

// errOf 还原结果里的错误。
func (m message) errOf() error {
	if m.Err == "" {
		return nil
	}
	return errors.New(m.Err)
}
