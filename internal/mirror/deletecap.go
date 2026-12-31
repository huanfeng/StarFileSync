package mirror

import (
	"context"
	"errors"
	"sync"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/fserrors"
	"github.com/rclone/rclone/fs/operations"
)

// errTooManyDeletes 表示正式运行时要删除的文件超过了允许的数量（预演或确认之后源又少了文件）。
var errTooManyDeletes = fserrors.FatalError(errors.New("要删除的文件超过允许的数量，已中止（没有删除任何文件）"))

// deleteCap 统计一次镜像（含重试）中目标端多出来、将被删除的不同文件，超过 limit 时中止。
//
// 不能只靠 rclone 的 MaxDelete：启用回收站后，覆盖文件时若当天回收站里已有同名旧版本，或存储不支持
// 移动（如 S3，需复制再删除），rclone 也计为一次删除，反复改动的文件会让正常的镜像误报超限。
// rclone 在比对阶段就报告全部待删文件，传输完成后才删除，因此超限时还没有删除任何文件。
type deleteCap struct {
	limit int64 // <0 表示不限制

	mu    sync.Mutex
	files map[string]struct{}
}

// watch 返回会在超限时取消的 ctx；exceeded 在 sync 返回后调用。
func (d *deleteCap) watch(ctx context.Context) (_ context.Context, exceeded func() bool) {
	ctx, cancel := context.WithCancelCause(ctx)
	ctx = operations.WithLogger(ctx, func(_ context.Context, sigil operations.Sigil, _, dst fs.DirEntry, _ error) {
		o, ok := dst.(fs.Object)
		if sigil != operations.MissingOnSrc || !ok {
			return
		}
		d.mu.Lock()
		defer d.mu.Unlock()
		d.files[o.Remote()] = struct{}{}
		if d.limit >= 0 && int64(len(d.files)) > d.limit {
			cancel(errTooManyDeletes)
		}
	})
	return ctx, func() bool {
		over := context.Cause(ctx) == errTooManyDeletes
		cancel(nil)
		return over
	}
}

func (d *deleteCap) count() int64 {
	d.mu.Lock()
	defer d.mu.Unlock()
	return int64(len(d.files))
}
