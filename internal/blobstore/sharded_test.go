package blobstore

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/kopia/kopia/repo/blob"
	"github.com/kopia/kopia/repo/blob/filesystem"
	"github.com/kopia/kopia/repo/blob/sharded"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

// treeOf 返回 dir 下所有文件的相对路径（斜杠分隔）→ 内容。
func treeOf(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(b)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return out
}

func sortedKeys(m map[string]string) []string {
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	sort.Strings(ks)
	return ks
}

func openLocal(t *testing.T, dir string, isCreate bool) blob.Storage {
	t.Helper()
	id := "ep-" + filepath.Base(dir)
	useResolver(t, endpoint.Endpoint{ID: id, Name: "local", Kind: endpoint.KindLocal, Path: dir})
	st, err := New(context.Background(), &Options{EndpointID: id}, isCreate)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	t.Cleanup(func() { st.Close(context.Background()) })
	return st
}

// openRcloneSharded 在本地目录上构造 rclone sharded 适配器（webdav/smb 使用的同一实现）。
func openRcloneSharded(t *testing.T, dir string, isCreate bool) blob.Storage {
	t.Helper()
	ctx := context.Background()
	f, err := endpoint.NewFs(ctx, endpoint.Endpoint{ID: "rc", Name: "rc", Kind: endpoint.KindLocal, Path: dir}, "")
	if err != nil {
		t.Fatalf("NewFs: %v", err)
	}
	st, err := newShardedStorage(ctx, f, Options{EndpointID: "rc"}, isCreate)
	if err != nil {
		t.Fatalf("newShardedStorage: %v", err)
	}
	return st
}

// shardedOpeners 列出所有写 sharded 布局的实现：New(local) → kopia filesystem；rclone 适配器。
var shardedOpeners = map[string]func(t *testing.T, dir string, isCreate bool) blob.Storage{
	"NativeLocal":   openLocal,
	"RcloneSharded": openRcloneSharded,
}

func TestSharded_LayoutMatchesKopiaFilesystem(t *testing.T) {
	for name, open := range shardedOpeners {
		t.Run(name, func(t *testing.T) { testLayoutMatchesKopiaFilesystem(t, open) })
	}
}

func testLayoutMatchesKopiaFilesystem(t *testing.T, open func(*testing.T, string, bool) blob.Storage) {
	ctx := context.Background()
	ids := []blob.ID{idP1, idShort, "xn0_0123456789abcdef0123456789abcdef-s0123456789abcdef-c1"}

	// 1) 两个独立目录：kopia filesystem（与我们相同的 {3,3} 分片）和我们的适配器各写同一批 blob，
	//    得到的相对路径与内容（含 .shards 参数文件）完全相同。
	kdir, odir := t.TempDir(), t.TempDir()
	kst, err := filesystem.New(ctx, &filesystem.Options{Path: kdir, Options: sharded.Options{DirectoryShards: []int{3, 3}}}, true)
	if err != nil {
		t.Fatalf("kopia filesystem.New: %v", err)
	}
	ost := open(t, odir, true)
	for _, id := range ids {
		putBlob(t, kst, id, "data-"+string(id))
		putBlob(t, ost, id, "data-"+string(id))
	}
	kt, ot := treeOf(t, kdir), treeOf(t, odir)
	if strings.Join(sortedKeys(kt), "\n") != strings.Join(sortedKeys(ot), "\n") {
		t.Fatalf("layout differs:\nkopia: %v\nours:  %v", sortedKeys(kt), sortedKeys(ot))
	}
	for k, v := range kt {
		if ot[k] != v {
			t.Fatalf("content of %s differs: kopia %q, ours %q", k, v, ot[k])
		}
	}
	if _, ok := ot[sharded.ParametersFile]; !ok {
		t.Fatalf("missing %s in %v", sharded.ParametersFile, sortedKeys(ot))
	}
	if _, ok := ot["p01/234/56789abcdef0123456789abcdef.f"]; !ok {
		t.Fatalf("expected {3,3} sharded path, got %v", sortedKeys(ot))
	}

	// 2) 官方 `kopia repo connect filesystem`（isCreate=false、不指定分片）能读回我们写的仓库。
	kread, err := filesystem.New(ctx, &filesystem.Options{Path: odir}, false)
	if err != nil {
		t.Fatalf("kopia connect: %v", err)
	}
	for _, id := range ids {
		got, err := getBlob(t, kread, id, 0, -1)
		if err != nil || string(got) != "data-"+string(id) {
			t.Fatalf("kopia read %s = %q, %v", id, got, err)
		}
	}
}

// 官方 kopia 新建仓库默认 {1,3} 分片并写入 .shards；我们打开它时必须遵从 .shards，而不是套用 {3,3}。
func TestSharded_HonorsExistingShardsFile(t *testing.T) {
	for name, open := range shardedOpeners {
		t.Run(name, func(t *testing.T) { testHonorsExistingShardsFile(t, open) })
	}
}

func testHonorsExistingShardsFile(t *testing.T, open func(*testing.T, string, bool) blob.Storage) {
	ctx := context.Background()
	dir := t.TempDir()
	kst, err := filesystem.New(ctx, &filesystem.Options{Path: dir}, true) // nil 分片 + isCreate → {1,3}
	if err != nil {
		t.Fatalf("kopia filesystem.New: %v", err)
	}
	putBlob(t, kst, idP1, "from-kopia")

	ost := open(t, dir, false)
	got, err := getBlob(t, ost, idP1, 0, -1)
	if err != nil || string(got) != "from-kopia" {
		t.Fatalf("our read = %q, %v", got, err)
	}
	putBlob(t, ost, idP2, "from-us")
	got, err = getBlob(t, kst, idP2, 0, -1)
	if err != nil || string(got) != "from-us" {
		t.Fatalf("kopia read of our blob = %q, %v", got, err)
	}
	if _, ok := treeOf(t, dir)["p/fed/cba9876543210fedcba9876543210.f"]; !ok {
		t.Fatalf("expected {1,3} path, got %v", sortedKeys(treeOf(t, dir)))
	}
}

// failingBytes 声称有 n 字节，但读到一半就报错。
type failingBytes struct{ n int }

var errInjected = errors.New("injected read failure")

func (b failingBytes) Length() int { return b.n }

func (b failingBytes) WriteTo(w io.Writer) (int64, error) {
	n, err := w.Write(make([]byte, b.n/2))
	if err != nil {
		return int64(n), err
	}
	return int64(n), errInjected
}

func (b failingBytes) Reader() io.ReadSeekCloser {
	return &failingReader{remaining: b.n / 2}
}

type failingReader struct{ remaining int }

func (r *failingReader) Read(p []byte) (int, error) {
	if r.remaining == 0 {
		return 0, errInjected
	}
	n := min(len(p), r.remaining)
	clear(p[:n])
	r.remaining -= n
	return n, nil
}

func (r *failingReader) Seek(int64, int) (int64, error) { return 0, errors.New("seek unsupported") }
func (r *failingReader) Close() error                   { return nil }

func TestSharded_AtomicPut(t *testing.T) {
	for name, open := range shardedOpeners {
		t.Run(name, func(t *testing.T) { testAtomicPut(t, open) })
	}
}

func testAtomicPut(t *testing.T, open func(*testing.T, string, bool) blob.Storage) {
	ctx := context.Background()
	dir := t.TempDir()
	st := open(t, dir, true)

	if err := st.PutBlob(ctx, idP1, failingBytes{n: 1 << 20}, blob.PutOptions{}); err == nil {
		t.Fatalf("PutBlob with failing data succeeded")
	}
	if got := listIDs(t, st, ""); len(got) != 0 {
		t.Fatalf("failed put is visible: %v", got)
	}
	for k := range treeOf(t, dir) {
		if k != sharded.ParametersFile {
			t.Fatalf("leftover file after failed put: %s", k)
		}
	}

	// 覆盖写失败时，旧内容保持不变。
	putBlob(t, st, idP1, "old")
	if err := st.PutBlob(ctx, idP1, failingBytes{n: 1 << 20}, blob.PutOptions{}); err == nil {
		t.Fatalf("overwrite with failing data succeeded")
	}
	got, err := getBlob(t, st, idP1, 0, -1)
	if err != nil || string(got) != "old" {
		t.Fatalf("after failed overwrite = %q, %v", got, err)
	}
	for k := range treeOf(t, dir) {
		if strings.Contains(k, ".tmp") {
			t.Fatalf("leftover temp file: %s", k)
		}
	}
}

// 仓库目录消失（挂载失效、远端暂时 404）时列举必须报错，不能当作空仓库：
// 维护的 GC 会把"列不到"的 pack 当作未引用而删除。kopia filesystem/webdav 后端都是报错。
func TestSharded_ListMissingDirFails(t *testing.T) {
	for name, open := range shardedOpeners {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			dir := filepath.Join(t.TempDir(), "repo")
			if err := os.MkdirAll(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			st := open(t, dir, true)
			if err := st.PutBlob(ctx, "p0123456789abcdef", sliceBytes("x"), blob.PutOptions{}); err != nil {
				t.Fatalf("PutBlob: %v", err)
			}
			if err := os.RemoveAll(dir); err != nil {
				t.Fatal(err)
			}
			err := st.ListBlobs(ctx, "", func(blob.Metadata) error { return nil })
			if err == nil {
				t.Fatal("ListBlobs on missing repository directory succeeded, want error")
			}
		})
	}
}
