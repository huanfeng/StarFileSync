package blobstore

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path"
	"strings"
	"time"

	"github.com/kopia/kopia/repo/blob"
	"github.com/kopia/kopia/repo/blob/retrying"
	"github.com/kopia/kopia/repo/blob/sharded"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/operations"
)

// shardedStorage 是 webdav/smb 端点的 rclone 适配器，与 kopia filesystem/webdav 后端结构相同：
// 嵌入 sharded.Storage，目录分片和 .shards 参数文件由 kopia 自己的 sharded 包处理，因此布局字节级一致。
type shardedStorage struct {
	sharded.Storage
	base
}

func newShardedStorage(ctx context.Context, f fs.Fs, opts Options, isCreate bool) (blob.Storage, error) {
	if isCreate {
		if err := f.Mkdir(ctx, ""); err != nil {
			return nil, fmt.Errorf("blobstore: create repository directory: %w", err)
		}
	}
	// 与 kopia 官方 webdav 后端一样，外面套一层重试：网络文件系统偶发的瞬时错误
	// 会被指数退避重试，ErrBlobNotFound 等语义错误不重试。
	return retrying.NewWrapper(&shardedStorage{
		Storage: sharded.New(&rcloneImpl{f: f}, "", sharded.Options{DirectoryShards: []int{3, 3}}, isCreate),
		base:    base{f: f, opts: opts},
	}), nil
}

// rcloneImpl 实现 sharded.Impl。路径相对于 fs 根，以 "/" 分隔。
type rcloneImpl struct {
	f fs.Fs
}

// remotePath 把 sharded 传入的路径规范化为 rclone remote（RootPath 为 "" 时列目录会传入 "/xxx"）。
func remotePath(p string) string {
	return strings.TrimPrefix(path.Clean("/"+p), "/")
}

func (r *rcloneImpl) GetBlobFromPath(ctx context.Context, _, filePath string, offset, length int64, output blob.OutputBuffer) error {
	return getRange(ctx, r.f, remotePath(filePath), offset, length, output)
}

func (r *rcloneImpl) GetMetadataFromPath(ctx context.Context, _, filePath string) (blob.Metadata, error) {
	return statObject(ctx, r.f, remotePath(filePath))
}

// PutBlobInPath 先写临时文件再改名，保证失败时不会留下可见的半截 blob。
// 已知限制（主控已搁置）：rclone smb 后端不 fsync，断电后可能出现已改名但数据未落盘的 blob。
// 临时文件名不以 sharded.CompleteBlobSuffix 结尾，kopia 列举时会忽略它。
func (r *rcloneImpl) PutBlobInPath(ctx context.Context, _, filePath string, data blob.Bytes, opts blob.PutOptions) error {
	if err := checkPutOptions(opts); err != nil {
		return err
	}
	final := remotePath(filePath)
	suffix, err := randHex(8)
	if err != nil {
		return err
	}
	tmp := final + ".tmp-" + suffix

	tmpObj, err := putObject(ctx, r.f, tmp, data)
	if err != nil {
		return r.cleanupTemp(ctx, tmp, err)
	}
	obj, err := operations.Move(ctx, r.f, nil, final, tmpObj)
	if err != nil {
		return r.cleanupTemp(ctx, tmp, fmt.Errorf("%s: rename from temp: %w", final, err))
	}
	if opts.GetModTime != nil {
		*opts.GetModTime = obj.ModTime(ctx)
	}
	return nil
}

func (r *rcloneImpl) cleanupTemp(ctx context.Context, tmp string, cause error) error {
	if err := removeObject(ctx, r.f, tmp); err != nil {
		fs.Errorf(r.f, "blobstore: remove temp file after failed put: %v", err)
	}
	return cause
}

func (r *rcloneImpl) DeleteBlobInPath(ctx context.Context, _, filePath string) error {
	return removeObject(ctx, r.f, remotePath(filePath))
}

// ReadDir 把 rclone 的目录项转换为 os.FileInfo。
//
// 目录不存在时返回错误（与 kopia filesystem/webdav 后端一致，sharded.ListBlobs 也不做容忍）：
// 挂载失效或远端暂时 404 若被当成空目录，维护的 GC 会把列不到的 pack 当作未引用而删除。
// sharded 只会列举父目录列出的子目录，正常情况下不会遇到不存在的目录。
func (r *rcloneImpl) ReadDir(ctx context.Context, dir string) ([]os.FileInfo, error) {
	entries, err := r.f.List(ctx, remotePath(dir))
	if err != nil {
		return nil, fmt.Errorf("%s: list: %w", dir, err)
	}
	out := make([]os.FileInfo, 0, len(entries))
	for _, e := range entries {
		fi := entryInfo{name: path.Base(e.Remote()), modTime: e.ModTime(ctx)}
		switch e.(type) {
		case fs.Directory:
			fi.dir = true
		case fs.Object:
			fi.size = e.Size()
		default:
			continue
		}
		out = append(out, fi)
	}
	return out, nil
}

// entryInfo 是 rclone 目录项的 os.FileInfo 视图。
type entryInfo struct {
	name    string
	size    int64
	modTime time.Time
	dir     bool
}

func (e entryInfo) Name() string       { return e.name }
func (e entryInfo) Size() int64        { return e.size }
func (e entryInfo) ModTime() time.Time { return e.modTime }
func (e entryInfo) IsDir() bool        { return e.dir }
func (e entryInfo) Sys() any           { return nil }

func (e entryInfo) Mode() os.FileMode {
	if e.dir {
		return os.ModeDir | 0o700
	}
	return 0o600
}

func randHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("blobstore: random temp suffix: %w", err)
	}
	return hex.EncodeToString(b), nil
}
