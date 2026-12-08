package blobstore

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/kopia/kopia/repo/blob"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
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

func TestConnectionInfo_OnlyEndpointIDAndSubPath(t *testing.T) {
	useResolver(t, endpoint.Endpoint{
		ID: "ep-s", Name: "n", Kind: endpoint.KindLocal, Path: t.TempDir(),
		Params:  map[string]string{"user": "alice"},
		Secrets: map[string]string{"pass": "hunter2"},
	})
	st, err := New(context.Background(), &Options{EndpointID: "ep-s", SubPath: "sub"}, true)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer st.Close(context.Background())

	b, err := json.Marshal(st.ConnectionInfo())
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	want := `{"type":"wfs-rclone","config":{"endpointID":"ep-s","subPath":"sub"}}`
	if string(b) != want {
		t.Fatalf("ConnectionInfo JSON = %s, want %s", b, want)
	}
}
