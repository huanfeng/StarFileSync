package mirror

import (
	"context"
	"fmt"
	"path"

	"github.com/rclone/rclone/fs"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// RunEndpoints 打开源端点下的 srcSub 与目标端点下的 dstSub，然后执行 Run。
// opt.NewDstFs 为 nil 时自动设为在目标端点 "<dstSub>/<sub>" 上打开 Fs（回收站需要）。
//
// 供不能直接依赖 rclone 的调用方（runner）使用：它们只需提供端点配置。
func RunEndpoints(ctx context.Context, src endpoint.Endpoint, srcSub string, dst endpoint.Endpoint, dstSub string,
	opt Options, onProgress func(Progress)) Result {
	sfs, err := endpoint.NewFs(ctx, src, srcSub)
	if err != nil {
		return errResult(ctx, fmt.Errorf("打开源目录: %w", err))
	}
	dfs, err := endpoint.NewFs(ctx, dst, dstSub)
	if err != nil {
		return errResult(ctx, fmt.Errorf("打开目标目录: %w", err))
	}
	if opt.NewDstFs == nil {
		opt.NewDstFs = func(ctx context.Context, sub string) (fs.Fs, error) {
			return endpoint.NewFs(ctx, dst, path.Join(dstSub, sub))
		}
	}
	return Run(ctx, sfs, dfs, opt, onProgress)
}
