//go:build integration

package blobstore

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/kopia/kopia/repo/blob"
	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/operations"
	"github.com/rclone/rclone/fs/walk"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

// TestIntegration_S3Contract 在真实 S3（如 scripts/it-env.sh 起的 minio）上经 New 跑合约。
func TestIntegration_S3Contract(t *testing.T) {
	ep := os.Getenv("STARFILESYNC_IT_S3_ENDPOINT")
	if ep == "" {
		t.Skip("STARFILESYNC_IT_S3_* not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	e := endpoint.Endpoint{
		ID: "it-s3", Name: "it-s3", Kind: endpoint.KindS3,
		Path:   os.Getenv("STARFILESYNC_IT_S3_BUCKET") + "/starfilesync-it-blobstore",
		Params: map[string]string{"provider": "Minio", "endpoint": ep, "env_auth": "false", "region": "us-east-1"},
		Secrets: map[string]string{
			"access_key_id":     os.Getenv("STARFILESYNC_IT_S3_ACCESS_KEY"),
			"secret_access_key": os.Getenv("STARFILESYNC_IT_S3_SECRET_KEY"),
		},
	}
	// kopia s3 后端不建 bucket；借 rclone 建好（已存在时无操作）。
	f, err := endpoint.NewFs(ctx, e, "")
	if err != nil {
		t.Fatalf("NewFs: %v", err)
	}
	if err := f.Mkdir(ctx, ""); err != nil {
		t.Fatalf("create bucket: %v", err)
	}

	useResolver(t, e)
	sub := fmt.Sprintf("run-%d", time.Now().UnixNano())
	st, err := New(ctx, &Options{EndpointID: e.ID, SubPath: sub}, true)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer st.Close(ctx)
	t.Cleanup(func() {
		ids, _ := blob.ListAllBlobs(context.Background(), st, "")
		for _, m := range ids {
			_ = st.DeleteBlob(context.Background(), m.BlobID)
		}
	})

	if typ := st.(*nativeStorage).Storage.ConnectionInfo().Type; typ != "s3" {
		t.Fatalf("inner storage type = %q, want kopia s3", typ)
	}
	runContract(t, st, false)

	// 平铺布局：对象键为 <prefix>/<SubPath>/<blobID>，与 kopia s3 后端 prefix 一致。
	entries, err := f.List(ctx, sub)
	if err != nil {
		t.Fatalf("list via rclone: %v", err)
	}
	found := map[string]bool{}
	for _, en := range entries {
		found[en.Remote()] = true
	}
	if !found[sub+"/"+string(idP1)] {
		t.Fatalf("expected flat key %s/%s, got %v", sub, idP1, found)
	}
}

// smbITEndpoint 从 STARFILESYNC_IT_SMB_* 构造端点；未设置时跳过。
func smbITEndpoint(t *testing.T) endpoint.Endpoint {
	t.Helper()
	h := os.Getenv("STARFILESYNC_IT_SMB_HOST")
	if h == "" {
		t.Skip("STARFILESYNC_IT_SMB_* not set")
	}
	params := map[string]string{"host": h, "user": os.Getenv("STARFILESYNC_IT_SMB_USER")}
	if p := os.Getenv("STARFILESYNC_IT_SMB_PORT"); p != "" {
		params["port"] = p
	}
	return endpoint.Endpoint{
		ID: "it-smb", Name: "it-smb", Kind: endpoint.KindSMB,
		Path:    os.Getenv("STARFILESYNC_IT_SMB_SHARE") + "/starfilesync-it-blobstore",
		Params:  params,
		Secrets: map[string]string{"pass": os.Getenv("STARFILESYNC_IT_SMB_PASS")},
	}
}

// TestIntegration_SMBContract 在真实 SMB 共享上经 New 跑严格合约，并检查 sharded 布局。
func TestIntegration_SMBContract(t *testing.T) {
	e := smbITEndpoint(t)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	useResolver(t, e)
	sub := fmt.Sprintf("run-%d", time.Now().UnixNano())
	st, err := New(ctx, &Options{EndpointID: e.ID, SubPath: sub}, true)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer st.Close(ctx)
	f, err := endpoint.NewFs(ctx, e, "")
	if err != nil {
		t.Fatalf("NewFs: %v", err)
	}
	t.Cleanup(func() { _ = operations.Purge(context.Background(), f, sub) })

	// sharded 存储外面套了 retrying 包装，不能再断言具体类型，改看 DisplayName。
	if _, native := st.(*nativeStorage); native || !strings.HasPrefix(st.DisplayName(), "starfilesync-rclone:") {
		t.Fatalf("smb endpoint storage = %T (%s), want retrying-wrapped sharded storage", st, st.DisplayName())
	}
	runContract(t, st, true)

	// 共享上的布局与 kopia filesystem 后端相同（.shards + 3/3 分片 + .f 后缀），且无残留临时文件。
	var files []string
	if err := walk.ListR(ctx, f, sub, true, -1, walk.ListObjects, func(es fs.DirEntries) error {
		for _, en := range es {
			files = append(files, strings.TrimPrefix(en.Remote(), sub+"/"))
		}
		return nil
	}); err != nil {
		t.Fatalf("walk: %v", err)
	}
	has := map[string]bool{}
	for _, p := range files {
		has[p] = true
		if strings.Contains(p, ".tmp-") {
			t.Errorf("leftover temp file %s", p)
		}
	}
	for _, want := range []string{".shards", "p01/234/56789abcdef0123456789abcdef.f"} {
		if !has[want] {
			t.Errorf("smb layout missing %s, got %v", want, files)
		}
	}
}
