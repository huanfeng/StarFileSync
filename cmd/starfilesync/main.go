// starfilesync 是 StarFileSync 的备份服务入口。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"runtime/debug"
	"syscall"
	"time"
	_ "time/tzdata" // 内嵌时区数据：镜像/系统缺 tzdata 时 TZ=Asia/Shanghai 仍然生效

	"github.com/huanfeng/starfilesync/internal/api"
	"github.com/huanfeng/starfilesync/internal/blobstore"
	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/mirror"
	"github.com/huanfeng/starfilesync/internal/notify"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/store"
	"github.com/huanfeng/starfilesync/internal/webui"
	"github.com/huanfeng/starfilesync/internal/worker"
)

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println(version)
		return
	}
	if len(os.Args) == 2 && os.Args[1] == worker.Command {
		limitMemory(workerMemoryLimit)
		os.Exit(worker.Main())
	}
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

// version 由 -ldflags "-X main.version=..." 注入。
var version = "dev"

// 软内存上限（未设置 GOMEMLIMIT 时）。备份、镜像、校验在子进程里执行，跑完即退出；
// 常驻进程只在浏览、恢复备份时用到较多内存。测量见 docs/perf-baseline.md。
const (
	workerMemoryLimit = 256 << 20
	serverMemoryLimit = 256 << 20
)

func limitMemory(n int64) {
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(n)
	}
}

// trimMemory 定期把用完的内存还给系统：浏览、恢复备份会让堆涨到上限附近，
// 而 Go 在空闲时归还得很慢，常驻进程会长时间占着。
func trimMemory(ctx context.Context) {
	const (
		interval  = 2 * time.Minute
		threshold = 32 << 20
	)
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		var m runtime.MemStats
		runtime.ReadMemStats(&m)
		if m.HeapInuse+m.HeapIdle-m.HeapReleased > threshold {
			debug.FreeOSMemory()
		}
	}
}

func run() error {
	limitMemory(serverMemoryLimit)
	cfg, err := config.Load(os.Args[1:], os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置错误:", err)
		os.Exit(2)
	}
	if err := cfg.EnsureDataDir(); err != nil {
		return err
	}
	st, err := store.Open(cfg.DBPath())
	if err != nil {
		return err
	}
	defer st.Close()

	pw, err := config.InitialPassword(os.Getenv)
	if err != nil {
		return err
	}
	if set, err := api.EnsureAdmin(context.Background(), st, pw); err != nil {
		return err
	} else if set {
		slog.Info("已按预设的初始密码完成管理员设置，请登录后修改")
	}

	// settings 中的 node_name 优先于 --node-name。
	name, err := api.ResolveNodeName(context.Background(), st, cfg.NodeName)
	if err != nil {
		return err
	}
	cfg.NodeName = name

	blobstore.Register(st.GetEndpoint)
	// 镜像失败时记录逐文件错误（FailedPaths 与首个错误）；日志输出格式不变。
	mirror.InstallErrorCapture()
	mgr := repomgr.New(cfg, st)

	// 先占端口：端口冲突时直接退出，不启动调度（否则到期任务会被启动后立即取消）。
	ln, err := net.Listen("tcp", cfg.Listen)
	if err != nil {
		return fmt.Errorf("监听 %s: %w", cfg.Listen, err)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	localToken, err := config.EnsureLocalToken(cfg.DataDir)
	if err != nil {
		return err
	}
	paused, err := api.LoadPaused(context.Background(), st)
	if err != nil {
		return err
	}
	rn := runner.New(st, mgr, time.Now)
	exe, err := os.Executable()
	if err != nil {
		return fmt.Errorf("确定程序路径: %w", err)
	}
	rn.UseOps(worker.Client{Exe: exe, DataDir: cfg.DataDir}.Ops())
	go trimMemory(ctx)
	rn.SetPaused(paused)
	nt := notify.New(st, notify.DefaultSenders(), time.Now)
	nt.SetNodeName(cfg.NodeName)
	nt.Start(ctx)
	rn.Subscribe(nt.Handle)
	rn.Start(ctx)

	mux := http.NewServeMux()
	mux.Handle("/api/", api.New(api.Deps{Store: st, Repos: mgr, Runner: rn, Notifier: nt, NodeName: cfg.NodeName,
		Version: version, DataDir: cfg.DataDir, InDocker: os.Getenv("STARFILESYNC_IN_DOCKER") == "1", LocalToken: localToken}).Handler())
	mux.Handle("/", webui.Handler())

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.Serve(ln) }()
	slog.Info("starfilesync 已启动", "version", version, "listen", cfg.Listen, "dataDir", cfg.DataDir)

	var serveErr error
	select {
	case <-ctx.Done():
		// 立即恢复默认信号处理：关闭过程中再按一次 Ctrl-C 直接退出。
		stop()
		slog.Info("收到退出信号，正在关闭（再次按 Ctrl-C 强制退出）")
	case serveErr = <-errCh:
		stop()
	}

	// 先停调度并等待运行中的备份退出，再关闭 HTTP 与存储。
	rn.Wait()
	nt.Wait()
	shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutCtx); err != nil {
		slog.Warn("http shutdown", "err", err)
	}
	if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
		return serveErr
	}
	return nil
}
