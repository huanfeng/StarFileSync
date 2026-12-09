package blobstore

import (
	"context"
	"errors"
	"io"
	"testing"

	"github.com/kopia/kopia/repo/blob"
	"github.com/rclone/rclone/fs"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// flakyFs 让前 failPuts 次 Put 返回瞬时错误，模拟 SMB/WebDAV 偶发失败。
type flakyFs struct {
	fs.Fs
	failPuts int
	puts     int
}

func (f *flakyFs) Put(ctx context.Context, in io.Reader, src fs.ObjectInfo, opts ...fs.OpenOption) (fs.Object, error) {
	f.puts++
	if f.puts <= f.failPuts {
		return nil, errors.New("{Operation Failed}")
	}
	return f.Fs.Put(ctx, in, src, opts...)
}

func TestSharded_RetriesTransientErrors(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	base, err := endpoint.NewFs(ctx, endpoint.Endpoint{ID: "ep-flaky", Name: "x", Kind: endpoint.KindLocal, Path: dir}, "")
	if err != nil {
		t.Fatal(err)
	}
	flaky := &flakyFs{Fs: base, failPuts: 2}
	st, err := newShardedStorage(ctx, flaky, Options{EndpointID: "ep-flaky"}, true)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close(ctx)

	flaky.puts = 0
	flaky.failPuts = 2
	if err := st.PutBlob(ctx, idP1, sliceBytes("hello"), blob.PutOptions{}); err != nil {
		t.Fatalf("瞬时失败应被重试: %v", err)
	}
	if flaky.puts < 2 {
		t.Fatalf("puts=%d, 期望发生重试", flaky.puts)
	}
	// 语义错误不重试：缺失的 blob 立即返回 ErrBlobNotFound。
	var out outBuf
	if err := st.GetBlob(ctx, idQ1, 0, -1, &out); !errors.Is(err, blob.ErrBlobNotFound) {
		t.Fatalf("err=%v want ErrBlobNotFound", err)
	}
}
