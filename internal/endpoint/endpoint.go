// Package endpoint 定义存储端点（备份仓库所在的位置）模型。
package endpoint

import (
	"fmt"
	"path/filepath"
	"strings"
)

// Kind 是端点类型。
type Kind string

const (
	KindLocal  Kind = "local"
	KindS3     Kind = "s3"
	KindWebDAV Kind = "webdav"
	KindSMB    Kind = "smb"
	KindSFTP   Kind = "sftp"
)

// Mask 是敏感信息的脱敏占位符。
const Mask = "******"

// Endpoint 描述一个存储位置。Secrets 永不序列化进 JSON。
type Endpoint struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Kind    Kind              `json:"kind"`
	Path    string            `json:"path"`   // local 绝对路径；s3 为 bucket/prefix；webdav/smb 为根下路径（smb 为 share/path）；sftp 为服务器上的绝对路径
	Params  map[string]string `json:"params"` // 非敏感参数
	Secrets map[string]string `json:"-"`      // 敏感参数
}

// Validate 校验端点配置。
func (e Endpoint) Validate() error {
	if strings.TrimSpace(e.Name) == "" {
		return fmt.Errorf("endpoint: name is required")
	}
	switch e.Kind {
	case KindLocal:
		if !filepath.IsAbs(e.Path) {
			return fmt.Errorf("endpoint %q: local path must be absolute, got %q", e.Name, e.Path)
		}
	case KindS3:
		bucket, _, _ := strings.Cut(e.Path, "/")
		if bucket == "" {
			return fmt.Errorf("endpoint %q: s3 path must start with a bucket", e.Name)
		}
	case KindWebDAV, KindSMB:
		// 具体参数在连接时校验
	case KindSFTP:
		if strings.TrimSpace(e.Params["host"]) == "" {
			return fmt.Errorf("endpoint %q: sftp host is required", e.Name)
		}
		if strings.TrimSpace(e.Params["user"]) == "" {
			return fmt.Errorf("endpoint %q: sftp user is required", e.Name)
		}
		if e.Secrets["pass"] == "" && strings.TrimSpace(e.Params["key_file"]) == "" {
			return fmt.Errorf("endpoint %q: sftp needs a password or a private key file", e.Name)
		}
	default:
		return fmt.Errorf("endpoint %q: unknown kind %q", e.Name, e.Kind)
	}
	return nil
}

// Redacted 返回可安全展示的视图：Params 原样，每个 secret 键映射为 "******"（值为空则为 ""）。
func (e Endpoint) Redacted() map[string]any {
	m := make(map[string]any, len(e.Params)+len(e.Secrets))
	for k, v := range e.Params {
		m[k] = v
	}
	for k, v := range e.Secrets {
		if v == "" {
			m[k] = ""
		} else {
			m[k] = Mask
		}
	}
	return m
}
