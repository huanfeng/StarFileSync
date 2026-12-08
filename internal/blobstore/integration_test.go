//go:build integration

package blobstore

import (
	"context"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/kopia/kopia/repo/blob"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// TestIntegration_S3Contract 在真实 S3（如 scripts/it-env.sh 起的 minio）上经 New 跑合约。
func TestIntegration_S3Contract(t *testing.T) {
	ep := os.Getenv("WFS_IT_S3_ENDPOINT")
	if ep == "" {
		t.Skip("WFS_IT_S3_* not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	e := endpoint.Endpoint{
		ID: "it-s3", Name: "it-s3", Kind: endpoint.KindS3,
		Path:   os.Getenv("WFS_IT_S3_BUCKET") + "/wfs-it-blobstore",
		Params: map[string]string{"provider": "Minio", "endpoint": ep, "env_auth": "false", "region": "us-east-1"},
		Secrets: map[string]string{
			"access_key_id":     os.Getenv("WFS_IT_S3_ACCESS_KEY"),
			"secret_access_key": os.Getenv("WFS_IT_S3_SECRET_KEY"),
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
