// Package blobstore 把 rclone 后端适配成 kopia 的 blob.Storage。
//
// 布局与 kopia 原生后端字节级兼容，仓库可直接被官方 kopia CLI 打开：
//   - local/smb/webdav：sharded 目录结构（与 kopia filesystem/webdav 后端相同）；
//   - s3：平铺，对象键 <SubPath>/<blobID>（与 kopia s3 后端 prefix=<SubPath>/ 相同）。
//
// kopia 配置文件里只记录端点 ID 和子路径；凭据在运行时经 EndpointResolver 取得。
package blobstore

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/kopia/kopia/repo/blob"
	"github.com/rclone/rclone/fs"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// StorageType 是在 kopia 中注册的存储类型名。
const StorageType = "wfs-rclone"

// Options 是写入 kopia 配置文件的存储参数，不包含任何凭据。
type Options struct {
	EndpointID string `json:"endpointID"`
	SubPath    string `json:"subPath"`
}

// EndpointResolver 按 ID 取得端点（含凭据）。
type EndpointResolver func(ctx context.Context, id string) (endpoint.Endpoint, error)

var (
	registerOnce sync.Once
	resolverMu   sync.RWMutex
	resolver     EndpointResolver
)

// Register 设置端点解析器并向 kopia 注册 StorageType。进程启动时调用一次。
func Register(resolve EndpointResolver) {
	setResolver(resolve)
	registerOnce.Do(func() {
		blob.AddSupportedStorage(StorageType, Options{}, New)
	})
}

func setResolver(r EndpointResolver) {
	resolverMu.Lock()
	defer resolverMu.Unlock()
	resolver = r
}

func currentResolver() EndpointResolver {
	resolverMu.RLock()
	defer resolverMu.RUnlock()
	return resolver
}

// New 按 Options 打开存储。端点类型为 s3 时用平铺布局，其余用 sharded 布局。
func New(ctx context.Context, o *Options, isCreate bool) (blob.Storage, error) {
	resolve := currentResolver()
	if resolve == nil {
		return nil, errors.New("blobstore: Register was not called before New")
	}
	if o == nil || o.EndpointID == "" {
		return nil, errors.New("blobstore: endpoint ID is required")
	}
	e, err := resolve(ctx, o.EndpointID)
	if err != nil {
		return nil, fmt.Errorf("blobstore: resolve endpoint %q: %w", o.EndpointID, err)
	}

	opts := Options{EndpointID: o.EndpointID, SubPath: o.SubPath}
	if isFlatKind(e.Kind) {
		// kopia 依赖列举时返回的时间戳；rclone s3 默认要对每个对象额外 HEAD 一次读取 mtime 元数据，
		// 失败时还会退化为 time.Now()。改用服务端 LastModified，与 kopia s3 后端一致。
		ctx, ci := fs.AddConfig(ctx)
		ci.UseServerModTime = true
		f, err := endpoint.NewFs(ctx, e, o.SubPath)
		if err != nil {
			return nil, fmt.Errorf("blobstore: %w", err)
		}
		return newFlatStorage(f, opts), nil
	}

	f, err := endpoint.NewFs(ctx, e, o.SubPath)
	if err != nil {
		return nil, fmt.Errorf("blobstore: %w", err)
	}
	return newShardedStorage(ctx, f, opts, isCreate)
}

// isFlatKind 报告端点类型是否使用平铺布局。
func isFlatKind(k endpoint.Kind) bool {
	return k == endpoint.KindS3
}
