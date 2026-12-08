package blobstore

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/kopia/kopia/repo/blob"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/walk"
)

// flatStorage 把 blob 平铺存放为 <fs 根>/<blobID>，与 kopia s3 后端在 prefix=<SubPath>/ 时相同。
// S3 的 PUT（含分片上传）在完成前对读者不可见，因此直接写目标键即为原子写。
type flatStorage struct {
	base
}

func newFlatStorage(f fs.Fs, opts Options) blob.Storage {
	return &flatStorage{base: base{f: f, opts: opts}}
}

func (s *flatStorage) GetBlob(ctx context.Context, id blob.ID, offset, length int64, output blob.OutputBuffer) error {
	return getRange(ctx, s.f, string(id), offset, length, output)
}

func (s *flatStorage) GetMetadata(ctx context.Context, id blob.ID) (blob.Metadata, error) {
	m, err := statObject(ctx, s.f, string(id))
	m.BlobID = id
	return m, err
}

func (s *flatStorage) PutBlob(ctx context.Context, id blob.ID, data blob.Bytes, opts blob.PutOptions) error {
	if err := checkPutOptions(opts); err != nil {
		return err
	}
	obj, err := putObject(ctx, s.f, string(id), data)
	if err != nil {
		if obj != nil { // 写入长度不符：不能留下错误内容
			if rmErr := removeObject(ctx, s.f, string(id)); rmErr != nil {
				fs.Errorf(s.f, "blobstore: remove short blob %s: %v", id, rmErr)
			}
		}
		return err
	}
	if opts.GetModTime != nil {
		*opts.GetModTime = obj.ModTime(ctx)
	}
	return nil
}

func (s *flatStorage) DeleteBlob(ctx context.Context, id blob.ID) error {
	return removeObject(ctx, s.f, string(id))
}

// ListBlobs 递归列出全部对象并按前缀过滤；回调串行调用。
func (s *flatStorage) ListBlobs(ctx context.Context, prefix blob.ID, cb func(blob.Metadata) error) error {
	var mu sync.Mutex
	err := walk.ListR(ctx, s.f, "", true, -1, walk.ListObjects, func(entries fs.DirEntries) error {
		mu.Lock()
		defer mu.Unlock()
		for _, e := range entries {
			o, ok := e.(fs.Object)
			if !ok || !strings.HasPrefix(o.Remote(), string(prefix)) {
				continue
			}
			if err := cb(blob.Metadata{
				BlobID:    blob.ID(o.Remote()),
				Length:    o.Size(),
				Timestamp: o.ModTime(ctx),
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if isNotFound(err) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("blobstore: list %q: %w", prefix, err)
	}
	return nil
}
