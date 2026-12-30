//go:build integration

package endpoint

import (
	"bytes"
	"context"
	"io"
	"os"
	"testing"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/object"
)

func itEndpoints(t *testing.T) map[string]Endpoint {
	t.Helper()
	eps := map[string]Endpoint{}
	if ep := os.Getenv("STARFILESYNC_IT_S3_ENDPOINT"); ep != "" {
		eps["s3"] = Endpoint{ID: "it-s3", Name: "it-s3", Kind: KindS3,
			Path: os.Getenv("STARFILESYNC_IT_S3_BUCKET") + "/starfilesync-it",
			Params: map[string]string{"provider": "Minio", "endpoint": ep, "env_auth": "false",
				"access_key_id": os.Getenv("STARFILESYNC_IT_S3_ACCESS_KEY"), "region": "us-east-1"},
			Secrets: map[string]string{"secret_access_key": os.Getenv("STARFILESYNC_IT_S3_SECRET_KEY")}}
	}
	if u := os.Getenv("STARFILESYNC_IT_WEBDAV_URL"); u != "" {
		eps["webdav"] = Endpoint{ID: "it-webdav", Name: "it-webdav", Kind: KindWebDAV, Path: "starfilesync-it",
			Params:  map[string]string{"url": u, "vendor": "other", "user": os.Getenv("STARFILESYNC_IT_WEBDAV_USER")},
			Secrets: map[string]string{"pass": os.Getenv("STARFILESYNC_IT_WEBDAV_PASS")}}
	}
	if h := os.Getenv("STARFILESYNC_IT_SMB_HOST"); h != "" {
		params := map[string]string{"host": h, "user": os.Getenv("STARFILESYNC_IT_SMB_USER")}
		if p := os.Getenv("STARFILESYNC_IT_SMB_PORT"); p != "" {
			params["port"] = p
		}
		eps["smb"] = Endpoint{ID: "it-smb", Name: "it-smb", Kind: KindSMB,
			Path:    os.Getenv("STARFILESYNC_IT_SMB_SHARE") + "/starfilesync-it",
			Params:  params,
			Secrets: map[string]string{"pass": os.Getenv("STARFILESYNC_IT_SMB_PASS")}}
	}
	return eps
}

func TestIntegration_Backends(t *testing.T) {
	eps := itEndpoints(t)
	for _, k := range []string{"s3", "webdav", "smb"} {
		e, ok := eps[k]
		if !ok {
			t.Run(k, func(t *testing.T) { t.Skipf("STARFILESYNC_IT_%s_* not set", k) })
			continue
		}
		t.Run(k, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			f, err := NewFs(ctx, e, "")
			if err != nil {
				t.Fatal(err)
			}
			// 根目录可能尚未创建，先 Mkdir 再 Probe
			if err := f.Mkdir(ctx, ""); err != nil {
				t.Fatalf("mkdir: %v", err)
			}
			if _, err := Probe(ctx, e); err != nil {
				t.Fatal(err)
			}
			data := []byte("starfilesync integration")
			info := object.NewStaticObjectInfo("probe.txt", time.Now(), int64(len(data)), true, nil, nil)
			if _, err := f.Put(ctx, bytes.NewReader(data), info); err != nil {
				t.Fatalf("put: %v", err)
			}
			o, err := f.NewObject(ctx, "probe.txt")
			if err != nil {
				t.Fatalf("new object: %v", err)
			}
			rc, err := o.Open(ctx)
			if err != nil {
				t.Fatal(err)
			}
			got, _ := io.ReadAll(rc)
			rc.Close()
			if !bytes.Equal(got, data) {
				t.Fatalf("got %q", got)
			}
			if err := o.Remove(ctx); err != nil {
				t.Fatal(err)
			}
			var _ fs.Fs = f
		})
	}
}

// 端点路径尚未创建：探测应成功并带提示；路径不会因探测而被创建。
func TestIntegration_ProbeMissingDir(t *testing.T) {
	for k, e := range itEndpoints(t) {
		t.Run(k, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
			defer cancel()
			e.Path += "-missing-" + time.Now().Format("150405")
			note, err := Probe(ctx, e)
			if err != nil {
				t.Fatalf("Probe: %v", err)
			}
			if note == "" {
				t.Fatal("期望带「目录尚不存在」提示")
			}
		})
	}
}
