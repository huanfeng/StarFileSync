package endpoint

import (
	"context"
	"errors"
	"fmt"
	"path"
	"sort"

	"github.com/rclone/rclone/fs"
)

// ErrDirNotFound 表示要列举的目录不存在（包装 rclone 的 fs.ErrorDirNotFound）。
var ErrDirNotFound = errors.New("directory not found")

// ListDirs 列出端点下 sub（相对 e.Path）的直接子目录名，按名称排序，只含目录。
// 最多返回 limit 个，超出时 truncated 为 true；limit<=0 表示不限。
// 目录不存在时返回的错误满足 errors.Is(err, ErrDirNotFound)。
func ListDirs(ctx context.Context, e Endpoint, sub string, limit int) (names []string, truncated bool, err error) {
	f, err := NewFs(ctx, e, sub)
	if err != nil {
		return nil, false, err
	}
	entries, err := f.List(ctx, "")
	if err != nil {
		if errors.Is(err, fs.ErrorDirNotFound) {
			return nil, false, fmt.Errorf("%w: %w", ErrDirNotFound, err)
		}
		return nil, false, fmt.Errorf("endpoint %q: list: %w", e.Name, err)
	}
	names = []string{}
	for _, en := range entries {
		if _, ok := en.(fs.Directory); ok {
			names = append(names, path.Base(en.Remote()))
		}
	}
	sort.Strings(names)
	if limit > 0 && len(names) > limit {
		names, truncated = names[:limit], true
	}
	return names, truncated, nil
}

// FileExists 报告端点下 sub 目录中是否存在名为 name 的文件；目录不存在视为不存在。
func FileExists(ctx context.Context, e Endpoint, sub, name string) (bool, error) {
	f, err := NewFs(ctx, e, sub)
	if err != nil {
		return false, err
	}
	_, err = f.NewObject(ctx, name)
	switch {
	case err == nil:
		return true, nil
	case errors.Is(err, fs.ErrorObjectNotFound), errors.Is(err, fs.ErrorDirNotFound):
		return false, nil
	}
	return false, fmt.Errorf("endpoint %q: stat %s: %w", e.Name, name, err)
}
