package endpoint

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// ErrHostKeyUnconfirmed 表示 SFTP 端点还没有确认过服务器的主机密钥。
// rclone 在没有 host_keys 时会跳过校验，这里直接拒绝连接，避免把密码发给冒充的服务器。
var ErrHostKeyUnconfirmed = errors.New("尚未确认服务器的主机密钥，请先测试连接并核对指纹")

const hostKeyTimeout = 10 * time.Second

// HostKey 是 SFTP 服务器出示的主机密钥。
type HostKey struct {
	Key         string // "算法 base64公钥"，即 rclone host_keys 的一项
	Fingerprint string // SHA256:…，与 ssh-keygen -l 的输出一致
}

// MatchedBy 报告密钥是否已在 hostKeys（逗号分隔的 host_keys 值）中。
func (k HostKey) MatchedBy(hostKeys string) bool {
	for _, e := range strings.Split(hostKeys, ",") {
		if strings.TrimSpace(e) == k.Key {
			return true
		}
	}
	return false
}

// errHostKeySeen 用于拿到主机密钥后立即中止握手，此时还没有发送任何凭据。
var errHostKeySeen = errors.New("host key captured")

// FetchHostKey 连接 SFTP 服务器取得主机密钥，不进行认证。
func FetchHostKey(ctx context.Context, e Endpoint) (HostKey, error) {
	port := strings.TrimSpace(e.Params["port"])
	if port == "" {
		port = "22"
	}
	addr := net.JoinHostPort(strings.TrimSpace(e.Params["host"]), port)
	ctx, cancel := context.WithTimeout(ctx, hostKeyTimeout)
	defer cancel()
	conn, err := (&net.Dialer{}).DialContext(ctx, "tcp", addr)
	if err != nil {
		return HostKey{}, fmt.Errorf("endpoint %q: connect: %w", e.Name, err)
	}
	defer conn.Close()
	if d, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(d)
	}

	var got ssh.PublicKey
	_, _, _, err = ssh.NewClientConn(conn, addr, &ssh.ClientConfig{
		User: "hostkey",
		HostKeyCallback: func(_ string, _ net.Addr, key ssh.PublicKey) error {
			got = key
			return errHostKeySeen
		},
	})
	if got == nil {
		return HostKey{}, fmt.Errorf("endpoint %q: read host key: %w", e.Name, err)
	}
	return HostKey{
		Key:         got.Type() + " " + base64.StdEncoding.EncodeToString(got.Marshal()),
		Fingerprint: ssh.FingerprintSHA256(got),
	}, nil
}
