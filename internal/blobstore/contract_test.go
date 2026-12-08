package blobstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/kopia/kopia/repo/blob"
	kopiawebdav "github.com/kopia/kopia/repo/blob/webdav"
	_ "github.com/rclone/rclone/backend/memory" // 仅测试：平铺布局的合约测试（裁定 R3）
	"github.com/rclone/rclone/fs"
	"golang.org/x/net/webdav"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// ---- 测试用 blob.Bytes / blob.OutputBuffer（kopia 的 gather 包是 internal，无法引入）----

type sliceBytes []byte

func (b sliceBytes) Length() int { return len(b) }

func (b sliceBytes) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(b)
	return int64(n), err
}

func (b sliceBytes) Reader() io.ReadSeekCloser { return nopSeekCloser{bytes.NewReader(b)} }

type nopSeekCloser struct{ io.ReadSeeker }

func (nopSeekCloser) Close() error { return nil }

type outBuf struct{ bytes.Buffer }

func (o *outBuf) Length() int { return o.Len() }

// ---- 合约 ----

// 长于 20 字符的 ID 会被 sharded 分片（kopia 的 maxNonShardedLength=20），短 ID 放在根目录。
const (
	idP1    = blob.ID("p0123456789abcdef0123456789abcdef")
	idP2    = blob.ID("pfedcba9876543210fedcba9876543210")
	idQ1    = blob.ID("q0123456789abcdef0123456789abcdef")
	idShort = blob.ID("kopia.repository")
)

func getBlob(t *testing.T, st blob.Storage, id blob.ID, offset, length int64) ([]byte, error) {
	t.Helper()
	var out outBuf
	err := st.GetBlob(context.Background(), id, offset, length, &out)
	return out.Bytes(), err
}

func putBlob(t *testing.T, st blob.Storage, id blob.ID, data string) {
	t.Helper()
	if err := st.PutBlob(context.Background(), id, sliceBytes(data), blob.PutOptions{}); err != nil {
		t.Fatalf("PutBlob(%s): %v", id, err)
	}
}

func listIDs(t *testing.T, st blob.Storage, prefix blob.ID) map[blob.ID]int64 {
	t.Helper()
	got := map[blob.ID]int64{}
	err := st.ListBlobs(context.Background(), prefix, func(m blob.Metadata) error {
		got[m.BlobID] = m.Length
		return nil
	})
	if err != nil {
		t.Fatalf("ListBlobs(%q): %v", prefix, err)
	}
	return got
}

func runContract(t *testing.T, st blob.Storage) {
	ctx := context.Background()

	t.Run("EmptyList", func(t *testing.T) {
		if got := listIDs(t, st, ""); len(got) != 0 {
			t.Fatalf("empty storage lists %v", got)
		}
	})

	t.Run("PutGetRange", func(t *testing.T) {
		putBlob(t, st, idP1, "0123456789")
		got, err := getBlob(t, st, idP1, 0, -1)
		if err != nil || string(got) != "0123456789" {
			t.Fatalf("full get = %q, %v", got, err)
		}
		got, err = getBlob(t, st, idP1, 2, 3)
		if err != nil || string(got) != "234" {
			t.Fatalf("range get = %q, %v", got, err)
		}
		got, err = getBlob(t, st, idP1, 0, 0)
		if err != nil || len(got) != 0 {
			t.Fatalf("zero-length get = %q, %v", got, err)
		}
		for _, r := range [][2]int64{{8, 5}, {10, 1}, {100, 1}, {-1, 2}} {
			if _, err := getBlob(t, st, idP1, r[0], r[1]); !errors.Is(err, blob.ErrInvalidRange) {
				t.Fatalf("get(offset=%d,length=%d) err = %v, want ErrInvalidRange", r[0], r[1], err)
			}
		}
		md, err := st.GetMetadata(ctx, idP1)
		if err != nil || md.Length != 10 || md.BlobID != idP1 || md.Timestamp.IsZero() {
			t.Fatalf("GetMetadata = %+v, %v", md, err)
		}
	})

	t.Run("NotFound", func(t *testing.T) {
		missing := blob.ID("x0123456789abcdef0123456789abcdef")
		if _, err := getBlob(t, st, missing, 0, -1); !errors.Is(err, blob.ErrBlobNotFound) {
			t.Fatalf("Get missing err = %v", err)
		}
		if _, err := getBlob(t, st, missing, 0, 0); !errors.Is(err, blob.ErrBlobNotFound) {
			t.Fatalf("Get missing (len 0) err = %v", err)
		}
		if _, err := st.GetMetadata(ctx, missing); !errors.Is(err, blob.ErrBlobNotFound) {
			t.Fatalf("GetMetadata missing err = %v", err)
		}
		if err := st.DeleteBlob(ctx, missing); err != nil {
			t.Fatalf("Delete missing err = %v", err)
		}
	})

	t.Run("ListPrefix", func(t *testing.T) {
		putBlob(t, st, idP2, "abc")
		putBlob(t, st, idQ1, "abcd")
		putBlob(t, st, idShort, "ab")

		got := listIDs(t, st, "p")
		want := map[blob.ID]int64{idP1: 10, idP2: 3}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("ListBlobs(p) = %v, want %v", got, want)
		}
		got = listIDs(t, st, "")
		want = map[blob.ID]int64{idP1: 10, idP2: 3, idQ1: 4, idShort: 2}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Fatalf("ListBlobs('') = %v, want %v", got, want)
		}
		got = listIDs(t, st, "kopia.")
		if fmt.Sprint(got) != fmt.Sprint(map[blob.ID]int64{idShort: 2}) {
			t.Fatalf("ListBlobs(kopia.) = %v", got)
		}
	})

	t.Run("Overwrite", func(t *testing.T) {
		putBlob(t, st, idP2, "new-content")
		got, err := getBlob(t, st, idP2, 0, -1)
		if err != nil || string(got) != "new-content" {
			t.Fatalf("after overwrite get = %q, %v", got, err)
		}
		if l := listIDs(t, st, idP2)[idP2]; l != int64(len("new-content")) {
			t.Fatalf("listed length after overwrite = %d", l)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		if err := st.DeleteBlob(ctx, idQ1); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		if _, err := getBlob(t, st, idQ1, 0, -1); !errors.Is(err, blob.ErrBlobNotFound) {
			t.Fatalf("Get after delete err = %v", err)
		}
		if _, ok := listIDs(t, st, "")[idQ1]; ok {
			t.Fatalf("deleted blob still listed")
		}
	})

	t.Run("GetModTime", func(t *testing.T) {
		var mt time.Time
		if err := st.PutBlob(ctx, idShort, sliceBytes("xy"), blob.PutOptions{GetModTime: &mt}); err != nil {
			t.Fatalf("PutBlob: %v", err)
		}
		if mt.IsZero() {
			t.Fatalf("GetModTime not populated")
		}
	})

	t.Run("UnsupportedOptions", func(t *testing.T) {
		err := st.PutBlob(ctx, idShort, sliceBytes("z"), blob.PutOptions{DoNotRecreate: true})
		if !errors.Is(err, blob.ErrUnsupportedPutBlobOption) {
			t.Fatalf("DoNotRecreate err = %v", err)
		}
		err = st.PutBlob(ctx, idShort, sliceBytes("z"), blob.PutOptions{RetentionMode: blob.Governance, RetentionPeriod: 1})
		if !errors.Is(err, blob.ErrUnsupportedPutBlobOption) {
			t.Fatalf("retention err = %v", err)
		}
	})

	t.Run("Misc", func(t *testing.T) {
		if st.IsReadOnly() {
			t.Fatalf("IsReadOnly = true")
		}
		if _, err := st.GetCapacity(ctx); !errors.Is(err, blob.ErrNotAVolume) {
			t.Fatalf("GetCapacity err = %v", err)
		}
		if err := st.ExtendBlobRetention(ctx, idP1, blob.ExtendOptions{}); err != nil {
			t.Fatalf("ExtendBlobRetention err = %v", err)
		}
		ci := st.ConnectionInfo()
		if ci.Type != StorageType {
			t.Fatalf("ConnectionInfo.Type = %q", ci.Type)
		}
		if _, ok := ci.Config.(*Options); !ok {
			t.Fatalf("ConnectionInfo.Config = %T", ci.Config)
		}
		if st.DisplayName() == "" {
			t.Fatalf("empty DisplayName")
		}
		if err := st.FlushCaches(ctx); err != nil {
			t.Fatalf("FlushCaches: %v", err)
		}
	})
}

// ---- 各后端跑一遍合约 ----

// useResolver 注册 resolver，并在测试结束时恢复。
func useResolver(t *testing.T, eps ...endpoint.Endpoint) {
	t.Helper()
	prev := currentResolver()
	Register(func(_ context.Context, id string) (endpoint.Endpoint, error) {
		for _, e := range eps {
			if e.ID == id {
				return e, nil
			}
		}
		return endpoint.Endpoint{}, fmt.Errorf("no endpoint %q", id)
	})
	t.Cleanup(func() { setResolver(prev) })
}

func TestContract_LocalSharded(t *testing.T) {
	useResolver(t, endpoint.Endpoint{ID: "ep-local", Name: "local", Kind: endpoint.KindLocal, Path: t.TempDir()})
	st, err := New(context.Background(), &Options{EndpointID: "ep-local", SubPath: "repo"}, true)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer st.Close(context.Background())
	if _, ok := st.(*shardedStorage); !ok {
		t.Fatalf("local endpoint storage = %T, want *shardedStorage", st)
	}
	runContract(t, st)
}

func TestContract_WebDAVSharded(t *testing.T) {
	davRoot := t.TempDir()
	srv := httptest.NewServer(&webdav.Handler{FileSystem: webdav.Dir(davRoot), LockSystem: webdav.NewMemLS()})
	defer srv.Close()
	useResolver(t, endpoint.Endpoint{
		ID: "ep-dav", Name: "dav", Kind: endpoint.KindWebDAV, Path: "base",
		Params: map[string]string{"url": srv.URL, "vendor": "other"},
	})
	st, err := New(context.Background(), &Options{EndpointID: "ep-dav", SubPath: "repo"}, true)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	defer st.Close(context.Background())
	if _, ok := st.(*shardedStorage); !ok {
		t.Fatalf("webdav endpoint storage = %T, want *shardedStorage", st)
	}
	runContract(t, st)

	// 服务器上的布局与 kopia webdav/filesystem 后端相同。
	tree := treeOf(t, filepath.Join(davRoot, "base", "repo"))
	for _, want := range []string{".shards", "p01/234/56789abcdef0123456789abcdef.f", "kopia.repository.f"} {
		if _, ok := tree[want]; !ok {
			t.Fatalf("webdav layout missing %s, got %v", want, sortedKeys(tree))
		}
	}

	// 官方 `kopia repo connect webdav` 能读回我们写的仓库。
	kst, err := kopiawebdav.New(context.Background(), &kopiawebdav.Options{URL: srv.URL + "/base/repo"}, false)
	if err != nil {
		t.Fatalf("kopia webdav.New: %v", err)
	}
	got, err := getBlob(t, kst, idP1, 0, -1)
	if err != nil || string(got) != "0123456789" {
		t.Fatalf("kopia webdav read = %q, %v", got, err)
	}
}

func TestContract_MemoryFlat(t *testing.T) {
	ctx := context.Background()
	f, err := fs.NewFs(ctx, ":memory:bucket/prefix/repo")
	if err != nil {
		t.Fatalf("memory fs: %v", err)
	}
	st := newFlatStorage(f, Options{EndpointID: "ep-mem", SubPath: "repo"})
	runContract(t, st)

	// 平铺布局：对象键就是 <root>/<blobID>，与 kopia s3 后端 prefix=<SubPath>/ 时一致。
	root, err := fs.NewFs(ctx, ":memory:bucket")
	if err != nil {
		t.Fatalf("memory root fs: %v", err)
	}
	var keys []string
	entries, err := root.List(ctx, "prefix/repo")
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	for _, e := range entries {
		keys = append(keys, e.Remote())
	}
	sort.Strings(keys)
	want := []string{"prefix/repo/" + string(idShort), "prefix/repo/" + string(idP1), "prefix/repo/" + string(idP2)}
	if strings.Join(keys, ",") != strings.Join(want, ",") {
		t.Fatalf("flat keys = %v, want %v", keys, want)
	}
}

func TestIsFlatKind(t *testing.T) {
	cases := map[endpoint.Kind]bool{
		endpoint.KindS3: true, endpoint.KindLocal: false, endpoint.KindSMB: false, endpoint.KindWebDAV: false,
	}
	for k, want := range cases {
		if got := isFlatKind(k); got != want {
			t.Errorf("isFlatKind(%s) = %v, want %v", k, got, want)
		}
	}
}
