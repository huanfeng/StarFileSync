package mirror

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sync"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/accounting"
	"github.com/rclone/rclone/fs/operations"
	"github.com/rclone/rclone/fs/walk"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

// ErrTrashNotFound 表示回收站里没有请求的日期或路径。
var ErrTrashNotFound = errors.New("回收站里没有这个文件或目录")

const restoreParallel = 4

// RestoreResult 是一次还原的结果。
type RestoreResult struct {
	Files, Bytes int64
	Skipped      int64    // 目标位置已有同名文件而跳过
	Failed       int64    // 还原失败
	FailedPaths  []string // 最多 maxFailedPaths 个
	FirstError   string
}

// ValidTrashDay 报告 day 是否是回收站的日期目录名。
func ValidTrashDay(day string) bool {
	_, err := time.Parse(trashDateLayout, day)
	return err == nil
}

// RestoreTrash 把镜像目标 dst/dstSub 的回收站中 day 那天的 rel（文件或目录，空表示当天全部）复制到
// to/toSub，保持相对路径与修改时间。回收站里的文件保留不动。overwrite 为 false 时跳过已存在的文件。
//
// 单个文件失败不影响其余文件，计入 Failed；返回的 err 表示没能开始或中途被取消。
func RestoreTrash(ctx context.Context, dst endpoint.Endpoint, dstSub, day, rel string, to endpoint.Endpoint, toSub string, overwrite bool) (RestoreResult, error) {
	var res RestoreResult
	if !ValidTrashDay(day) {
		return res, ErrTrashNotFound
	}
	group := newGroupName()
	ctx = accounting.WithStatsGroup(ctx, group)
	defer deleteGroup(group)

	from, err := endpoint.NewFs(ctx, dst, path.Join(dstSub, TrashDir, day))
	if err != nil {
		return res, fmt.Errorf("打开回收站: %w", err)
	}
	dest, err := endpoint.NewFs(ctx, to, toSub)
	if err != nil {
		return res, fmt.Errorf("打开还原位置: %w", err)
	}

	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var mu sync.Mutex
	copyOne := func(o fs.Object) {
		old, err := dest.NewObject(ctx, o.Remote())
		switch {
		case err == nil && !overwrite:
			mu.Lock()
			res.Skipped++
			mu.Unlock()
			return
		case errors.Is(err, fs.ErrorObjectNotFound), errors.Is(err, fs.ErrorDirNotFound):
			old, err = nil, nil
		}
		if err == nil {
			_, err = operations.Copy(ctx, dest, old, o.Remote(), o)
		}
		mu.Lock()
		defer mu.Unlock()
		if err == nil {
			res.Files++
			res.Bytes += o.Size()
			return
		}
		res.Failed++
		if res.FirstError == "" {
			res.FirstError = fmt.Sprintf("%s: %v", o.Remote(), err)
		}
		if len(res.FailedPaths) < maxFailedPaths {
			res.FailedPaths = append(res.FailedPaths, o.Remote())
		}
	}

	if rel != "" {
		o, err := from.NewObject(ctx, rel)
		if err == nil {
			copyOne(o)
			return res, ctx.Err()
		}
		if !errors.Is(err, fs.ErrorObjectNotFound) && !errors.Is(err, fs.ErrorIsDir) && !errors.Is(err, fs.ErrorDirNotFound) {
			return res, fmt.Errorf("读取回收站: %w", err)
		}
	}

	queue := make(chan fs.Object)
	var wg sync.WaitGroup
	for range restoreParallel {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for o := range queue {
				copyOne(o)
			}
		}()
	}
	err = walk.ListR(ctx, from, rel, true, -1, walk.ListObjects, func(entries fs.DirEntries) error {
		for _, e := range entries {
			if o, ok := e.(fs.Object); ok {
				select {
				case queue <- o:
				case <-ctx.Done():
					return ctx.Err()
				}
			}
		}
		return nil
	})
	close(queue)
	wg.Wait()
	switch {
	case errors.Is(err, fs.ErrorDirNotFound):
		return res, ErrTrashNotFound
	case err != nil:
		return res, fmt.Errorf("读取回收站: %w", err)
	}
	return res, ctx.Err()
}
