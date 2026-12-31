package blobstore

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kopia/kopia/repo/blob"
	"golang.org/x/net/webdav"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

func TestNew_FailsWithoutRegister(t *testing.T) {
	prev := currentResolver()
	setResolver(nil)
	t.Cleanup(func() { setResolver(prev) })

	_, err := New(context.Background(), &Options{EndpointID: "x"}, false)
	if err == nil || !strings.Contains(err.Error(), "Register") {
		t.Fatalf("New without Register err = %v", err)
	}
}

func TestNew_ResolverError(t *testing.T) {
	useResolver(t)
	_, err := New(context.Background(), &Options{EndpointID: "missing"}, false)
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("err = %v", err)
	}
}

func TestRegister_KopiaCanOpenByType(t *testing.T) {
	dir := t.TempDir()
	useResolver(t, endpoint.Endpoint{ID: "ep1", Name: "n", Kind: endpoint.KindLocal, Path: dir})
	st, err := blob.NewStorage(context.Background(), blob.ConnectionInfo{
		Type:   StorageType,
		Config: &Options{EndpointID: "ep1", SubPath: "r"},
	}, true)
	if err != nil {
		t.Fatalf("blob.NewStorage: %v", err)
	}
	defer st.Close(context.Background())
	putBlob(t, st, idShort, "hi")
}

// 所有端点类型的 ConnectionInfo 都只含端点 ID 与子路径（kopia 配置文件里不得出现凭据）。
func TestConnectionInfo_OnlyEndpointIDAndSubPath(t *testing.T) {
	// 假 S3：所有请求返回 404，足以让 kopia s3.New 完成（它只探测一次存储配置 blob）。
	s3srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
	}))
	defer s3srv.Close()
	davSrv := httptest.NewServer(&webdav.Handler{FileSystem: webdav.Dir(t.TempDir()), LockSystem: webdav.NewMemLS()})
	defer davSrv.Close()

	secrets := map[string]string{"pass": "hunter2", "access_key_id": "AKIDSECRET", "secret_access_key": "hunter2"}
	eps := []endpoint.Endpoint{
		{ID: "ep-local", Name: "l", Kind: endpoint.KindLocal, Path: t.TempDir(), Secrets: secrets},
		{ID: "ep-s3", Name: "s", Kind: endpoint.KindS3, Path: "bucket/pre",
			Params: map[string]string{"endpoint": s3srv.URL, "region": "us-east-1"}, Secrets: secrets},
		{ID: "ep-dav", Name: "d", Kind: endpoint.KindWebDAV, Path: "base",
			Params: map[string]string{"url": davSrv.URL, "vendor": "other", "user": "alice"}, Secrets: secrets},
	}
	useResolver(t, eps...)

	for _, e := range eps {
		t.Run(string(e.Kind), func(t *testing.T) {
			st, err := New(context.Background(), &Options{EndpointID: e.ID, SubPath: "sub"}, true)
			if err != nil {
				t.Fatalf("New: %v", err)
			}
			defer st.Close(context.Background())

			b, err := json.Marshal(st.ConnectionInfo())
			if err != nil {
				t.Fatalf("marshal: %v", err)
			}
			want := `{"type":"starfilesync-rclone","config":{"endpointID":"` + e.ID + `","subPath":"sub"}}`
			if string(b) != want {
				t.Fatalf("ConnectionInfo JSON = %s, want %s", b, want)
			}
		})
	}
}

func TestNew_UnknownKind(t *testing.T) {
	useResolver(t, endpoint.Endpoint{ID: "ep-x", Name: "x", Kind: "ftp"})
	if _, err := New(context.Background(), &Options{EndpointID: "ep-x"}, false); err == nil {
		t.Fatalf("New with unknown kind succeeded")
	}
}
