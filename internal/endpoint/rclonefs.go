package endpoint

import (
	"context"
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"

	_ "github.com/rclone/rclone/backend/local"
	_ "github.com/rclone/rclone/backend/s3"
	_ "github.com/rclone/rclone/backend/sftp"
	_ "github.com/rclone/rclone/backend/smb"
	_ "github.com/rclone/rclone/backend/webdav"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/config/configmap"
	"github.com/rclone/rclone/fs/config/obscure"
)

func init() {
	// obscure 包的 cryptBlock 是包级变量、无锁懒初始化；并发首次调用会触发数据竞争。
	// 在任何 NewFs 之前预热一次，之后只读。
	_ = obscure.MustObscure("x")
}

// newFsHook 仅供测试捕获传给 rclone 的配置。
var newFsHook func(name, root string, m configmap.Simple)

// obscuredKeys 是需要经 obscure 处理的密码类选项（rclone 的 IsPassword 选项）。
var obscuredKeys = map[Kind]map[string]bool{
	KindWebDAV: {"pass": true},
	KindSMB:    {"pass": true},
	KindSFTP:   {"pass": true, "key_file_pass": true},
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
	switch e.Kind {
	case KindLocal:
		root = filepath.Join(e.Path, sub)
	case KindSFTP:
		// rclone 把相对路径解释为登录用户的主目录；这里统一为服务器绝对路径，避免写到意外的位置。
		root = path.Join("/", root)
		if strings.TrimSpace(m["host_keys"]) == "" {
			return nil, fmt.Errorf("endpoint %q: %w", e.Name, ErrHostKeyUnconfirmed)
		}
		// 不在服务器上执行 shell 命令（NAS 常禁用 shell）；比对只用大小与修改时间。
		m["shell_type"] = "none"
		m["disable_hashcheck"] = "true"
	}
	name := "starfilesync-" + e.ID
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
//
// 根目录尚不存在（首次使用时会自动创建）不算失败：逐级向上探测父目录，
// 只要某一级能列出就返回成功，并给出 note 提示。向上最多到共享/桶根（smb、s3 的
// Path 首段）、webdav 的根；本机路径只看直接父目录，避免把拼错的路径当成可用。
// 其它错误（认证失败、主机不可达等）原样返回。
func Probe(ctx context.Context, e Endpoint) (note string, err error) {
	f, err := NewFs(ctx, e, "")
	if err != nil {
		return "", err
	}
	_, listErr := f.List(ctx, "")
	if listErr == nil {
		return "", nil
	}
	if !errors.Is(listErr, fs.ErrorDirNotFound) {
		return "", fmt.Errorf("endpoint %q: probe: %w", e.Name, listErr)
	}
	for _, parent := range ancestors(e) {
		pe := e
		pe.Path = parent
		pf, err := NewFs(ctx, pe, "")
		if err != nil {
			break
		}
		if _, err := pf.List(ctx, ""); err == nil {
			return "目录尚不存在，首次使用时会自动创建", nil
		} else if !errors.Is(err, fs.ErrorDirNotFound) {
			break
		}
	}
	return "", fmt.Errorf("endpoint %q: probe: %w", e.Name, listErr)
}

// ancestors 返回端点路径由近到远的各级父路径（Probe 的候选）。
// 本机只有直接父目录；smb、s3 到共享/桶根（Path 首段）为止；webdav 一直到根（空路径）。
func ancestors(e Endpoint) []string {
	if e.Kind == KindLocal {
		clean := filepath.Clean(e.Path)
		if p := filepath.Dir(clean); p != clean {
			return []string{p}
		}
		return nil
	}
	segs := strings.Split(strings.Trim(e.Path, "/"), "/")
	if segs[0] == "" {
		return nil // 已是根
	}
	min := 0 // 最少保留的段数
	if e.Kind == KindSMB || e.Kind == KindS3 {
		min = 1
	}
	var out []string
	for n := len(segs) - 1; n >= min; n-- {
		out = append(out, strings.Join(segs[:n], "/"))
	}
	return out
}
