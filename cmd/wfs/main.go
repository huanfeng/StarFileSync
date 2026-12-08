// wfs 是 wind-filesync 的备份服务入口。
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/huanfeng/wind-filesync/internal/api"
	"github.com/huanfeng/wind-filesync/internal/blobstore"
	"github.com/huanfeng/wind-filesync/internal/config"
	"github.com/huanfeng/wind-filesync/internal/repomgr"
	"github.com/huanfeng/wind-filesync/internal/runner"
	"github.com/huanfeng/wind-filesync/internal/store"
	"github.com/huanfeng/wind-filesync/internal/webui"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "错误:", err)
		os.Exit(1)
	}
}

func run() error {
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

	blobstore.Register(st.GetEndpoint)
	mgr := repomgr.New(cfg, st)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	rn := runner.New(st, mgr, time.Now)
	rn.Start(ctx)

	mux := http.NewServeMux()
	mux.Handle("/api/", api.New(api.Deps{Store: st, Repos: mgr, Runner: rn, NodeName: cfg.NodeName}).Handler())
	mux.Handle("/", webui.Handler())

	srv := &http.Server{
		Addr:              cfg.Listen,
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- srv.ListenAndServe() }()
	slog.Info("wfs 已启动", "listen", cfg.Listen, "dataDir", cfg.DataDir)

	var serveErr error
	select {
	case <-ctx.Done():
		slog.Info("收到退出信号，正在关闭")
	case serveErr = <-errCh:
		stop()
	}

	// 先停调度并等待运行中的备份退出，再关闭 HTTP 与存储。
	rn.Wait()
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
