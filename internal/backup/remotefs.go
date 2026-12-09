package backup

// 本文件是 backup 包内唯一调用 rclone 的地方（全局约束）：把 rclone fs.Fs 包装成 kopia 的只读
// fs.Directory / fs.File，使远端端点可以作为备份源。

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"sort"
	"time"

	"github.com/kopia/kopia/fs"
	rclonefs "github.com/rclone/rclone/fs"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

const (
	remoteDirMode  = os.ModeDir | 0o755
	remoteFileMode = os.FileMode(0o644)
)

// openRemoteSource 打开端点 ep 下子路径 sub 作为备份源根目录。
// 根目录不可访问或为空时返回错误（空源返回 ErrSourceEmpty），与本机源的检查一致。
func openRemoteSource(ctx context.Context, ep endpoint.Endpoint, sub string) (fs.Directory, error) {
	f, err := endpoint.NewFs(ctx, ep, sub)
	if err != nil {
		if errors.Is(err, rclonefs.ErrorIsFile) {
			return nil, fmt.Errorf("backup: source %q on endpoint %q is not a directory", sub, ep.Name)
		}
		return nil, fmt.Errorf("backup: source: %w", err)
	}
	entries, err := f.List(ctx, "")
	if err != nil {
		return nil, fmt.Errorf("backup: list source %q on endpoint %q: %w", sub, ep.Name, err)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("backup: %q on endpoint %q: %w", sub, ep.Name, ErrSourceEmpty)
	}
	name := path.Base(path.Clean("/" + sub))
	if name == "/" {
		name = ep.ID
	}
	return NewRemoteEntry(ctx, f, name), nil
}

// NewRemoteEntry 返回 rclone fs.Fs 根目录对应的只读 kopia 目录，name 为其名称。
// 目录内容在 Iterate 时按层列举（不预先递归遍历整棵树）；符号链接不支持（rclone 默认不暴露）。
func NewRemoteEntry(_ context.Context, f rclonefs.Fs, name string) fs.Directory {
	return &remoteDir{remoteEntry: remoteEntry{name: name, mode: remoteDirMode}, f: f}
}

// remoteEntry 是远端条目的公共元数据。属主与设备信息为零值。
type remoteEntry struct {
	name    string
	mode    os.FileMode
	size    int64
	modTime time.Time
}

func (e *remoteEntry) Name() string                { return e.name }
func (e *remoteEntry) Size() int64                 { return e.size }
func (e *remoteEntry) Mode() os.FileMode           { return e.mode }
func (e *remoteEntry) ModTime() time.Time          { return e.modTime }
func (e *remoteEntry) IsDir() bool                 { return e.mode.IsDir() }
func (e *remoteEntry) Sys() any                    { return nil }
func (e *remoteEntry) Owner() fs.OwnerInfo         { return fs.OwnerInfo{} }
func (e *remoteEntry) Device() fs.DeviceInfo       { return fs.DeviceInfo{} }
func (e *remoteEntry) LocalFilesystemPath() string { return "" }
func (e *remoteEntry) Close()                      {}

// remoteDir 是远端目录；remote 是相对 f 根的路径（根为 ""）。
type remoteDir struct {
	remoteEntry
	f      rclonefs.Fs
	remote string
}

var _ fs.Directory = (*remoteDir)(nil)

func (d *remoteDir) SupportsMultipleIterations() bool { return true }

func (d *remoteDir) Child(ctx context.Context, name string) (fs.Entry, error) {
	return fs.IterateEntriesAndFindChild(ctx, d, name) //nolint:wrapcheck
}

// Iterate 列举本层目录（rclone List 一次返回整层），按名称排序。
func (d *remoteDir) Iterate(ctx context.Context) (fs.DirectoryIterator, error) {
	list, err := d.f.List(ctx, d.remote)
	if err != nil {
		return nil, fmt.Errorf("list %q: %w", d.remote, err)
	}
	entries := make([]fs.Entry, 0, len(list))
	for _, item := range list {
		base := remoteEntry{name: path.Base(item.Remote()), modTime: item.ModTime(ctx)}
		switch v := item.(type) {
		case rclonefs.Object:
			base.mode = remoteFileMode
			base.size = v.Size()
			entries = append(entries, &remoteFile{remoteEntry: base, obj: v})
		case rclonefs.Directory:
			base.mode = remoteDirMode
			entries = append(entries, &remoteDir{remoteEntry: base, f: d.f, remote: item.Remote()})
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return fs.StaticIterator(entries, nil), nil
}

// remoteFile 是远端文件。
type remoteFile struct {
	remoteEntry
	obj rclonefs.Object
}

var _ fs.File = (*remoteFile)(nil)

func (f *remoteFile) Open(ctx context.Context) (fs.Reader, error) {
	rc, err := f.obj.Open(ctx)
	if err != nil {
		return nil, fmt.Errorf("open %q: %w", f.obj.Remote(), err)
	}
	return &remoteReader{ctx: ctx, file: f, rc: rc}, nil
}

// remoteReader 顺序读取远端对象。Seek 到其他位置时用 RangeOption 从该偏移重新打开；
// 后端不支持区间读取时重新打开失败，Seek 返回错误（只能顺序读）。
type remoteReader struct {
	ctx  context.Context
	file *remoteFile
	rc   io.ReadCloser
	pos  int64
}

func (r *remoteReader) Read(p []byte) (int, error) {
	n, err := r.rc.Read(p)
	r.pos += int64(n)
	return n, err //nolint:wrapcheck
}

func (r *remoteReader) Seek(offset int64, whence int) (int64, error) {
	var target int64
	switch whence {
	case io.SeekStart:
		target = offset
	case io.SeekCurrent:
		target = r.pos + offset
	case io.SeekEnd:
		target = r.file.size + offset
	default:
		return r.pos, fmt.Errorf("seek %q: invalid whence %d", r.file.obj.Remote(), whence)
	}
	if target < 0 {
		return r.pos, fmt.Errorf("seek %q: negative position %d", r.file.obj.Remote(), target)
	}
	if target == r.pos {
		return r.pos, nil
	}
	rc, err := r.file.obj.Open(r.ctx, &rclonefs.RangeOption{Start: target, End: -1})
	if err != nil {
		return r.pos, fmt.Errorf("seek %q to %d (backend may not support range reads): %w", r.file.obj.Remote(), target, err)
	}
	r.rc.Close() //nolint:errcheck
	r.rc = rc
	r.pos = target
	return r.pos, nil
}

func (r *remoteReader) Close() error {
	return r.rc.Close() //nolint:wrapcheck
}

func (r *remoteReader) Entry() (fs.Entry, error) {
	return r.file, nil
}
