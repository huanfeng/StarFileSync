package endpoint

import (
	"context"
	"fmt"
	"path"
	"path/filepath"

	_ "github.com/rclone/rclone/backend/local"
	_ "github.com/rclone/rclone/backend/s3"
	_ "github.com/rclone/rclone/backend/smb"
	_ "github.com/rclone/rclone/backend/webdav"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/config/obscure"
)

// newFsHook 仅供测试捕获传给 rclone 的配置。
var newFsHook func(name, root string, m configmap.Simple)

// obscuredKeys 是需要经 obscure 处理的密码类选项（rclone 的 IsPassword 选项）。
var obscuredKeys = map[Kind]map[string]bool{
	KindWebDAV: {"pass": true},
	KindSMB:    {"pass": true},
}

// NewFs 构造端点对应的 rclone fs.Fs。sub 为相对 e.Path 的子路径，可为空。
func NewFs(ctx context.Context, e Endpoint, sub string) (fs.Fs, error) {
	ri, err := fs.Find(string(e.Kind))
	if err != nil {
		return nil, fmt.Errorf("endpoint %q: backend %q: %w", e.Name, e.Kind, err)
	}
	m := configmap.Simple{}
	for k, v := range e.Params {
		m[k] = v
	}
	for k, v := range e.Secrets {
		if obscuredKeys[e.Kind][k] && v != "" {
			v = obscure.MustObscure(v)
		}
		m[k] = v
	}
	root := path.Join(e.Path, sub)
	if e.Kind == KindLocal {
		root = filepath.Join(e.Path, sub)
	}
	name := "wfs-" + e.ID
	if newFsHook != nil {
		newFsHook(name, root, m)
	}
	// configName 传空：不读 rclone 配置文件和 RCLONE_CONFIG_<name>_* 环境变量，
	// 但仍补全各选项的默认值（裸 configmap.Simple 没有默认值，如 s3 chunk_size）。
	cm := fs.ConfigMap(ri.Prefix, ri.Options, "", m)
	f, err := ri.NewFs(ctx, name, root, cm)
	if err != nil {
		return nil, fmt.Errorf("endpoint %q: open fs: %w", e.Name, err)
	}
	return f, nil
}

// Probe 列一次根目录以验证端点可用；错误带端点名。
func Probe(ctx context.Context, e Endpoint) error {
	f, err := NewFs(ctx, e, "")
	if err != nil {
		return err
	}
	if _, err := f.List(ctx, ""); err != nil {
		return fmt.Errorf("endpoint %q: probe: %w", e.Name, err)
	}
	return nil
}
