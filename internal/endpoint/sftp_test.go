package endpoint

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/pkg/sftp"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/object"
	"golang.org/x/crypto/ssh"
)

var fsTime = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// sftpServer 是进程内的 SFTP 服务器（用户 u / 密码 p），直接读写本机文件系统。
type sftpServer struct {
	host, port string
	logins     atomic.Int64 // 收到的密码认证次数
}

func newSigner(t *testing.T) ssh.Signer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	s, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func startSFTP(t *testing.T) *sftpServer {
	t.Helper()
	srv := &sftpServer{}
	cfg := &ssh.ServerConfig{PasswordCallback: func(c ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
		srv.logins.Add(1)
		if c.User() == "u" && string(pass) == "p" {
			return nil, nil
		}
		return nil, errors.New("denied")
	}}
	cfg.AddHostKey(newSigner(t))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	srv.host, srv.port, _ = net.SplitHostPort(ln.Addr().String())
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go serveSFTP(c, cfg)
		}
	}()
	return srv
}

func serveSFTP(c net.Conn, cfg *ssh.ServerConfig) {
	defer c.Close()
	_, chans, reqs, err := ssh.NewServerConn(c, cfg)
	if err != nil {
		return
	}
	go ssh.DiscardRequests(reqs)
	for nc := range chans {
		ch, creqs, err := nc.Accept()
		if err != nil {
			return
		}
		go func() {
			for r := range creqs {
				ok := r.Type == "subsystem" && strings.HasSuffix(string(r.Payload), "sftp")
				_ = r.Reply(ok, nil)
				if ok {
					go func() {
						if s, err := sftp.NewServer(ch); err == nil {
							_ = s.Serve()
						}
						ch.Close()
					}()
				}
			}
		}()
	}
}

func (s *sftpServer) endpoint(path, hostKeys string) Endpoint {
	p := map[string]string{"host": s.host, "port": s.port, "user": "u"}
	if hostKeys != "" {
		p["host_keys"] = hostKeys
	}
	return Endpoint{ID: "sftp-" + s.port + strconv.Itoa(len(hostKeys)), Name: "sftp", Kind: KindSFTP, Path: path,
		Params: p, Secrets: map[string]string{"pass": "p"}}
}

// 未确认主机密钥时拒绝连接，且不能把密码发出去；确认后可以读写。
func TestSFTP_HostKeyMustBeConfirmed(t *testing.T) {
	ctx := context.Background()
	srv := startSFTP(t)
	dir := t.TempDir()

	if _, err := NewFs(ctx, srv.endpoint(dir, ""), ""); !errors.Is(err, ErrHostKeyUnconfirmed) {
		t.Fatalf("want ErrHostKeyUnconfirmed, got %v", err)
	}
	hk, err := FetchHostKey(ctx, srv.endpoint(dir, ""))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(hk.Fingerprint, "SHA256:") || !strings.HasPrefix(hk.Key, "ssh-ed25519 ") {
		t.Fatalf("unexpected host key %+v", hk)
	}
	if n := srv.logins.Load(); n != 0 {
		t.Fatalf("password was sent %d times before the host key was confirmed", n)
	}

	f, err := NewFs(ctx, srv.endpoint(dir, hk.Key), "sub")
	if err != nil {
		t.Fatal(err)
	}
	info := object.NewStaticObjectInfo("a.txt", fsTime, 5, true, nil, nil)
	if _, err := f.Put(ctx, strings.NewReader("hello"), info); err != nil {
		t.Fatal(err)
	}
	o, err := f.NewObject(ctx, "a.txt")
	if err != nil {
		t.Fatal(err)
	}
	rc, err := o.Open(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer rc.Close()
	if b, _ := io.ReadAll(rc); string(b) != "hello" {
		t.Fatalf("read back %q", b)
	}
	if got := f.Root(); got != filepath.ToSlash(filepath.Join(dir, "sub")) {
		t.Fatalf("root = %q", got)
	}
}

// 服务器换了密钥（或被冒充）时必须拒绝，且不发送密码。
func TestSFTP_HostKeyMismatchRefused(t *testing.T) {
	ctx := context.Background()
	srv := startSFTP(t)
	other := newSigner(t).PublicKey()
	wrong := strings.TrimSpace(string(ssh.MarshalAuthorizedKey(other)))
	f, err := NewFs(ctx, srv.endpoint(t.TempDir(), wrong), "")
	if err == nil {
		_, err = f.List(ctx, "")
	}
	if err == nil {
		t.Fatal("mismatched host key must be refused")
	}
	if n := srv.logins.Load(); n != 0 {
		t.Fatalf("password was sent %d times to a server with the wrong key", n)
	}
}

// 不带前导斜杠的路径也按服务器绝对路径处理（目录选择器返回的就是这种形式）。
func TestSFTP_PathIsAbsolute(t *testing.T) {
	ctx := context.Background()
	srv := startSFTP(t)
	hk, err := FetchHostKey(ctx, srv.endpoint("/", ""))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.ToSlash(t.TempDir())
	f, err := NewFs(ctx, srv.endpoint(strings.TrimPrefix(dir, "/"), hk.Key), "")
	if err != nil {
		t.Fatal(err)
	}
	if f.Root() != dir {
		t.Fatalf("root = %q, want %q", f.Root(), dir)
	}
	if _, err := f.List(ctx, ""); err != nil && !errors.Is(err, fs.ErrorDirNotFound) {
		t.Fatal(err)
	}
}

func TestValidate_SFTP(t *testing.T) {
	ok := Endpoint{Name: "x", Kind: KindSFTP, Params: map[string]string{"host": "h", "user": "u", "key_file": "/k"}}
	if err := ok.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, drop := range []string{"host", "user", "key_file"} {
		p := map[string]string{"host": "h", "user": "u", "key_file": "/k"}
		delete(p, drop)
		if err := (Endpoint{Name: "x", Kind: KindSFTP, Params: p}).Validate(); err == nil {
			t.Errorf("missing %s must be rejected", drop)
		}
	}
}
