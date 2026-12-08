package blobstore

import (
	"context"
	"fmt"
	"net/url"
	"path"
	"path/filepath"
	"strings"

	"github.com/kopia/kopia/repo/blob"
	"github.com/kopia/kopia/repo/blob/filesystem"
	"github.com/kopia/kopia/repo/blob/s3"
	"github.com/kopia/kopia/repo/blob/sharded"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// defaultS3Endpoint 是未配置 endpoint 参数时使用的 AWS S3 地址。
const defaultS3Endpoint = "s3.amazonaws.com"

// nativeStorage 包装 kopia 原生后端，只改写 ConnectionInfo：
// kopia 配置文件里记录端点 ID 而不是原生后端的参数（其中含凭据）。
type nativeStorage struct {
	blob.Storage
	opts Options
}

func (n *nativeStorage) ConnectionInfo() blob.ConnectionInfo {
	o := n.opts
	return blob.ConnectionInfo{Type: StorageType, Config: &o}
}

// newLocalStorage 使用 kopia filesystem 后端（写临时文件 → fsync → rename）。
func newLocalStorage(ctx context.Context, e endpoint.Endpoint, opts Options, isCreate bool) (blob.Storage, error) {
	st, err := filesystem.New(ctx, &filesystem.Options{
		Path:    filepath.Join(e.Path, opts.SubPath),
		Options: sharded.Options{DirectoryShards: []int{3, 3}},
	}, isCreate)
	if err != nil {
		return nil, fmt.Errorf("blobstore: endpoint %q: open filesystem storage: %w", e.Name, err)
	}
	return &nativeStorage{Storage: st, opts: opts}, nil
}

// newS3Storage 使用 kopia s3 后端（按前缀服务端列举）。
func newS3Storage(ctx context.Context, e endpoint.Endpoint, opts Options, isCreate bool) (blob.Storage, error) {
	so, err := s3OptionsFor(e, opts.SubPath)
	if err != nil {
		return nil, err
	}
	st, err := s3.New(ctx, &so, isCreate)
	if err != nil {
		return nil, fmt.Errorf("blobstore: endpoint %q: open s3 storage: %w", e.Name, err)
	}
	return &nativeStorage{Storage: st, opts: opts}, nil
}

// s3OptionsFor 把 s3 端点映射为 kopia s3.Options。
//
// e.Path 为 "bucket[/prefix]"，与 sub 拼接后非空的前缀以 "/" 结尾；
// Params["endpoint"] 取主机部分，http 协议时关闭 TLS，缺省为 AWS；
// 凭据取自 Secrets（access_key_id 缺失时回退到 Params）。
func s3OptionsFor(e endpoint.Endpoint, sub string) (s3.Options, error) {
	full := strings.Trim(path.Join(e.Path, sub), "/")
	bucket, prefix, _ := strings.Cut(full, "/")
	if bucket == "" {
		return s3.Options{}, fmt.Errorf("blobstore: endpoint %q: s3 path must start with a bucket", e.Name)
	}
	if prefix != "" {
		prefix += "/"
	}

	host, noTLS, err := s3Host(e.Params["endpoint"])
	if err != nil {
		return s3.Options{}, fmt.Errorf("blobstore: endpoint %q: %w", e.Name, err)
	}

	accessKey := e.Secrets["access_key_id"]
	if accessKey == "" {
		accessKey = e.Params["access_key_id"]
	}

	return s3.Options{
		BucketName:      bucket,
		Prefix:          prefix,
		Endpoint:        host,
		DoNotUseTLS:     noTLS,
		Region:          e.Params["region"],
		AccessKeyID:     accessKey,
		SecretAccessKey: e.Secrets["secret_access_key"],
	}, nil
}

// s3Host 解析 endpoint 参数，返回主机（含端口）以及是否为明文 http。
func s3Host(raw string) (host string, noTLS bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return defaultS3Endpoint, false, nil
	}
	if !strings.Contains(raw, "://") {
		h, _, _ := strings.Cut(raw, "/")
		return h, false, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false, fmt.Errorf("invalid s3 endpoint %q: %w", raw, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		noTLS = true
	case "https":
	default:
		return "", false, fmt.Errorf("invalid s3 endpoint %q: unsupported scheme %q", raw, u.Scheme)
	}
	if u.Host == "" {
		return "", false, fmt.Errorf("invalid s3 endpoint %q: missing host", raw)
	}
	return u.Host, noTLS, nil
}
