// Package blobstore 为 kopia 提供 blob.Storage，仓库布局与 kopia 原生后端字节级兼容，
// 可直接被官方 kopia CLI 打开：
//   - local：kopia 原生 filesystem 后端（fsync 后 rename）；
//   - s3：kopia 原生 s3 后端，对象键 <prefix>/<SubPath>/<blobID>；
//   - webdav/smb/sftp：rclone 后端 + kopia sharded 目录结构（与 kopia filesystem/webdav 后端相同）。
//
// 三者在 kopia 配置文件里都只记录 StorageType 与端点 ID、子路径；凭据在运行时经 EndpointResolver 取得。
package blobstore

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/kopia/kopia/repo/blob"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

// StorageType 是在 kopia 中注册的存储类型名。
const StorageType = "starfilesync-rclone"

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

// New 按 Options 打开存储：local → kopia filesystem，s3 → kopia s3，webdav/smb/sftp → rclone sharded 适配器。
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
	switch e.Kind {
	case endpoint.KindLocal:
		return newLocalStorage(ctx, e, opts, isCreate)
	case endpoint.KindS3:
		return newS3Storage(ctx, e, opts, isCreate)
	case endpoint.KindWebDAV, endpoint.KindSMB, endpoint.KindSFTP:
		f, err := endpoint.NewFs(ctx, e, o.SubPath)
		if err != nil {
			return nil, fmt.Errorf("blobstore: %w", err)
		}
		return newShardedStorage(ctx, f, opts, isCreate)
	default:
		return nil, fmt.Errorf("blobstore: endpoint %q: unsupported kind %q", e.Name, e.Kind)
	}
}
