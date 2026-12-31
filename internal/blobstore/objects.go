package blobstore

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/kopia/kopia/repo/blob"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/object"
)

// base 实现 rclone 适配器中与布局无关的 blob.Storage 方法。
type base struct {
	f    fs.Fs
	opts Options
}

// ConnectionInfo 只返回端点 ID 和子路径，不含凭据。
func (b *base) ConnectionInfo() blob.ConnectionInfo {
	o := b.opts
	return blob.ConnectionInfo{Type: StorageType, Config: &o}
}

func (b *base) DisplayName() string {
	return fmt.Sprintf("starfilesync-rclone: endpoint %s (%s)", b.opts.EndpointID, b.f.String())
}

func (b *base) GetCapacity(context.Context) (blob.Capacity, error) {
	return blob.Capacity{}, blob.ErrNotAVolume
}

func (b *base) IsReadOnly() bool { return false }

func (b *base) FlushCaches(context.Context) error { return nil }

func (b *base) ExtendBlobRetention(context.Context, blob.ID, blob.ExtendOptions) error { return nil }

func (b *base) Close(ctx context.Context) error {
	if shutdown := b.f.Features().Shutdown; shutdown != nil {
		return shutdown(ctx)
	}
	return nil
}

// isNotFound 报告 rclone 错误是否表示对象（或其所在目录）不存在。
// 必须严格：sharded 在读 .shards 得到 ErrBlobNotFound 时会用默认参数覆盖它，误判会破坏仓库布局。
func isNotFound(err error) bool {
	return errors.Is(err, fs.ErrorObjectNotFound) || errors.Is(err, fs.ErrorDirNotFound)
}

func mapNotFound(remote string, err error) error {
	if isNotFound(err) {
		return fmt.Errorf("%s: %w", remote, blob.ErrBlobNotFound)
	}
	return fmt.Errorf("%s: %w", remote, err)
}

// getRange 读取 remote 的 [offset, offset+length)；length<0 表示读到结尾。
func getRange(ctx context.Context, f fs.Fs, remote string, offset, length int64, output blob.OutputBuffer) error {
	output.Reset()
	if offset < 0 {
		return fmt.Errorf("%s: offset %d: %w", remote, offset, blob.ErrInvalidRange)
	}
	obj, err := f.NewObject(ctx, remote)
	if err != nil {
		return mapNotFound(remote, err)
	}
	size := obj.Size()

	var opts []fs.OpenOption
	if length >= 0 {
		if size >= 0 && offset+length > size {
			return fmt.Errorf("%s: range [%d,+%d) beyond size %d: %w", remote, offset, length, size, blob.ErrInvalidRange)
		}
		if length == 0 {
			return nil
		}
		opts = append(opts, &fs.RangeOption{Start: offset, End: offset + length - 1})
	}

	rc, err := obj.Open(ctx, opts...)
	if err != nil {
		return mapNotFound(remote, err)
	}
	defer rc.Close() //nolint:errcheck

	var src io.Reader = rc
	if length >= 0 {
		src = io.LimitReader(rc, length)
	}
	n, err := io.Copy(output, src)
	if err != nil {
		return fmt.Errorf("%s: read: %w", remote, err)
	}
	if length < 0 && size >= 0 && n != size {
		return fmt.Errorf("%s: short read: got %d bytes, want %d", remote, n, size)
	}
	if err := blob.EnsureLengthExactly(output.Length(), length); err != nil {
		return fmt.Errorf("%s: %w", remote, err)
	}
	return nil
}

func statObject(ctx context.Context, f fs.Fs, remote string) (blob.Metadata, error) {
	obj, err := f.NewObject(ctx, remote)
	if err != nil {
		return blob.Metadata{}, mapNotFound(remote, err)
	}
	return blob.Metadata{Length: obj.Size(), Timestamp: obj.ModTime(ctx)}, nil
}

// checkPutOptions 拒绝不支持的 PutOptions（与 kopia filesystem/webdav 后端一致）。
func checkPutOptions(opts blob.PutOptions) error {
	switch {
	case opts.HasRetentionOptions():
		return fmt.Errorf("blob-retention: %w", blob.ErrUnsupportedPutBlobOption)
	case opts.DoNotRecreate:
		return fmt.Errorf("do-not-recreate: %w", blob.ErrUnsupportedPutBlobOption)
	case !opts.SetModTime.IsZero():
		return blob.ErrSetTimeUnsupported
	}
	return nil
}

// putObject 以已知长度上传 data 到 remote，并校验写入长度。
func putObject(ctx context.Context, f fs.Fs, remote string, data blob.Bytes) (fs.Object, error) {
	rd := data.Reader()
	defer rd.Close() //nolint:errcheck

	size := int64(data.Length())
	info := object.NewStaticObjectInfo(remote, time.Now(), size, true, nil, f)
	obj, err := f.Put(ctx, rd, info)
	if err != nil {
		return nil, fmt.Errorf("%s: put: %w", remote, err)
	}
	if got := obj.Size(); got >= 0 && got != size {
		return obj, fmt.Errorf("%s: put: wrote %d bytes, want %d", remote, got, size)
	}
	return obj, nil
}

// removeObject 删除 remote；不存在视为成功。
func removeObject(ctx context.Context, f fs.Fs, remote string) error {
	obj, err := f.NewObject(ctx, remote)
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("%s: %w", remote, err)
	}
	if err := obj.Remove(ctx); err != nil && !isNotFound(err) {
		return fmt.Errorf("%s: remove: %w", remote, err)
	}
	return nil
}
