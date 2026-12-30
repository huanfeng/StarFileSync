package browse

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/huanfeng/starfilesync/internal/backup"
	"github.com/huanfeng/starfilesync/internal/blobstore"
	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/store"
)

var curStore atomic.Pointer[store.Store]

func TestMain(m *testing.M) {
	blobstore.Register(func(ctx context.Context, id string) (endpoint.Endpoint, error) {
		st := curStore.Load()
		if st == nil {
			return endpoint.Endpoint{}, errors.New("test store not set")
		}
		return st.GetEndpoint(ctx, id)
	})
	os.Exit(m.Run())
}

const testRepo = "r1"

func newManager(t *testing.T) *repomgr.Manager {
	t.Helper()
	ctx := context.Background()
	cfg := config.Config{DataDir: t.TempDir(), NodeName: "node-t"}
	st, err := store.Open(filepath.Join(cfg.DataDir, "starfilesync.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	curStore.Store(st)
	t.Cleanup(func() { curStore.Store(nil) })
	if err := st.PutEndpoint(ctx, endpoint.Endpoint{ID: "ep1", Name: "local", Kind: endpoint.KindLocal, Path: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	m := repomgr.New(cfg, st)
	if err := m.Create(ctx, store.Repo{ID: testRepo, Name: "repo", EndpointID: "ep1", SubPath: "b", Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	return m
}

func writeFile(t *testing.T, p string, content []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, content, 0o644); err != nil {
		t.Fatal(err)
	}
}

// backupSrc 备份 src 并返回快照 ID。
func backupSrc(t *testing.T, m *repomgr.Manager, src string) string {
	t.Helper()
	res := backup.Run(context.Background(), m, store.Task{ID: "t1", Name: "t", SourcePath: src, TargetRepoIDs: []string{testRepo}, Enabled: true}, testRepo, nil)
	if res.Status != backup.StatusSuccess {
		t.Fatalf("backup: %s %v", res.Status, res.Err)
	}
	return res.SnapshotID
}

func TestListSnapshots(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), []byte("one"))
	id1 := backupSrc(t, m, src)
	time.Sleep(20 * time.Millisecond)
	writeFile(t, filepath.Join(src, "b.txt"), []byte("two"))
	id2 := backupSrc(t, m, src)
	other := t.TempDir()
	writeFile(t, filepath.Join(other, "z"), []byte("z"))
	backupSrc(t, m, other)

	snaps, err := ListSnapshots(context.Background(), m, testRepo, src)
	if err != nil {
		t.Fatal(err)
	}
	if len(snaps) != 2 || snaps[0].ID != id2 || snaps[1].ID != id1 {
		t.Fatalf("snaps = %+v, want [%s %s]", snaps, id2, id1)
	}
	if snaps[0].Source != src || snaps[0].Files != 2 || snaps[0].Bytes != 6 || snaps[0].Partial {
		t.Errorf("snap0 = %+v", snaps[0])
	}
	all, err := ListSnapshots(context.Background(), m, testRepo, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Errorf("all = %d, want 3", len(all))
	}
}

func TestListDir_Paged(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	for i := 0; i < 2500; i++ {
		writeFile(t, filepath.Join(src, "d", fmt.Sprintf("f%04d", i)), []byte{byte(i)})
	}
	if err := os.MkdirAll(filepath.Join(src, "d", "zdir"), 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, "d", "zdir", "x"), []byte("x"))
	id := backupSrc(t, m, src)

	es, total, err := ListDir(context.Background(), m, testRepo, id, "d", 1000, 1000)
	if err != nil {
		t.Fatal(err)
	}
	if total != 2501 || len(es) != 1000 {
		t.Fatalf("total=%d len=%d", total, len(es))
	}
	// 目录在前：zdir 是第 0 条，所以 offset=1000 的第一条是文件第 999 个（f0999）。
	if es[0].Name != "f0999" || es[999].Name != "f1998" {
		t.Errorf("page = %s..%s", es[0].Name, es[999].Name)
	}
	first, _, err := ListDir(context.Background(), m, testRepo, id, "d", 0, 5000)
	if err != nil {
		t.Fatal(err)
	}
	if len(first) != 1000 || !first[0].Dir || first[0].Name != "zdir" || first[1].Name != "f0000" {
		t.Errorf("first page head = %+v %+v", first[0], first[1])
	}
	root, total, err := ListDir(context.Background(), m, testRepo, id, "", 0, 10)
	if err != nil || total != 1 || root[0].Name != "d" {
		t.Errorf("root = %+v total=%d err=%v", root, total, err)
	}
}

func TestOpenFile_Content(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	data := make([]byte, 3<<20)
	if _, err := rand.Read(data); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(src, "sub", "big.bin"), data)
	id := backupSrc(t, m, src)

	r, e, err := OpenFile(context.Background(), m, testRepo, id, "sub/big.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if e.Name != "big.bin" || e.Size != int64(len(data)) || e.Dir {
		t.Errorf("entry = %+v", e)
	}
	h := sha256.New()
	if _, err := io.Copy(h, r); err != nil {
		t.Fatal(err)
	}
	if h.Sum(nil) == nil || fmt.Sprintf("%x", h.Sum(nil)) != fmt.Sprintf("%x", sha256.Sum256(data)) {
		t.Error("sha256 mismatch")
	}
	if _, err := r.Seek(1<<20, io.SeekStart); err != nil {
		t.Fatal(err)
	}
	buf := make([]byte, 100)
	if _, err := io.ReadFull(r, buf); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(buf, data[1<<20:1<<20+100]) {
		t.Error("content after Seek mismatch")
	}
	if err := r.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	if err := r.Close(); err != nil {
		t.Errorf("second Close: %v", err)
	}
	if _, _, err := OpenFile(context.Background(), m, testRepo, id, "sub"); !errors.Is(err, ErrIsDir) {
		t.Errorf("OpenFile(dir) err = %v", err)
	}
	if _, _, err := OpenFile(context.Background(), m, testRepo, id, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("OpenFile(missing) err = %v", err)
	}
}

func TestRestore_Subtree(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a", "x.txt"), []byte("xx"))
	writeFile(t, filepath.Join(src, "a", "deep", "y.txt"), []byte("yyy"))
	writeFile(t, filepath.Join(src, "b", "other.txt"), []byte("o"))
	mt := time.Date(2020, 5, 6, 7, 8, 9, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(src, "a", "deep", "y.txt"), mt, mt); err != nil {
		t.Fatal(err)
	}
	id := backupSrc(t, m, src)

	dest := filepath.Join(t.TempDir(), "out")
	if _, err := Restore(context.Background(), m, testRepo, id, "a", dest, false); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "deep", "y.txt"))
	if err != nil || string(got) != "yyy" {
		t.Fatalf("y.txt = %q %v", got, err)
	}
	fi, _ := os.Stat(filepath.Join(dest, "deep", "y.txt"))
	if !fi.ModTime().Equal(mt) {
		t.Errorf("mtime = %v, want %v", fi.ModTime(), mt)
	}
	if _, err := os.Stat(filepath.Join(dest, "x.txt")); err != nil {
		t.Error(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "b")); err == nil {
		t.Error("b should not be restored")
	}

	// 单个文件恢复到目录下。
	dest2 := filepath.Join(t.TempDir(), "one")
	if _, err := Restore(context.Background(), m, testRepo, id, "a/x.txt", dest2, false); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest2, "x.txt")); string(got) != "xx" {
		t.Errorf("single file = %q", got)
	}
}

func TestRestore_NoOverwriteByDefault(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a", "x.txt"), []byte("from snapshot"))
	id := backupSrc(t, m, src)

	dest := t.TempDir()
	writeFile(t, filepath.Join(dest, "x.txt"), []byte("local"))
	if _, err := Restore(context.Background(), m, testRepo, id, "a", dest, false); err == nil {
		t.Error("expected error when file exists and overwrite=false")
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "x.txt")); string(got) != "local" {
		t.Errorf("existing file changed to %q", got)
	}
	if _, err := Restore(context.Background(), m, testRepo, id, "a", dest, true); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dest, "x.txt")); string(got) != "from snapshot" {
		t.Errorf("overwrite=true content = %q", got)
	}
}

func TestBadPath(t *testing.T) {
	m := newManager(t) // 仓库存在也无所谓：校验先于仓库访问
	bad := []string{"..", "a/../../x", "/etc/passwd", "a/\x00b", "../a", `\x`}
	ctx := context.Background()
	for _, p := range bad {
		if _, _, err := ListDir(ctx, m, testRepo, "nosuch", p, 0, 10); !errors.Is(err, ErrBadPath) {
			t.Errorf("ListDir(%q) err = %v", p, err)
		}
		if _, _, err := OpenFile(ctx, m, testRepo, "nosuch", p); !errors.Is(err, ErrBadPath) {
			t.Errorf("OpenFile(%q) err = %v", p, err)
		}
		if _, err := Restore(ctx, m, testRepo, "nosuch", p, t.TempDir(), false); !errors.Is(err, ErrBadPath) {
			t.Errorf("Restore(%q) err = %v", p, err)
		}
		if err := WriteZip(ctx, m, testRepo, "nosuch", p, io.Discard); !errors.Is(err, ErrBadPath) {
			t.Errorf("WriteZip(%q) err = %v", p, err)
		}
	}
	// 未知仓库 + 非法路径：仍是 ErrBadPath。
	if _, _, err := ListDir(ctx, m, "ghost", "x", "..", 0, 1); !errors.Is(err, ErrBadPath) {
		t.Errorf("unknown repo err = %v", err)
	}
}

func TestWriteZip_Subtree(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	want := map[string]string{
		"a/one.txt":      "1",
		"a/sub/two.txt":  strings.Repeat("two", 1000),
		"a/sub/three.go": "package x",
	}
	for p, c := range want {
		writeFile(t, filepath.Join(src, filepath.FromSlash(p)), []byte(c))
	}
	writeFile(t, filepath.Join(src, "b", "no.txt"), []byte("no"))
	if err := os.MkdirAll(filepath.Join(src, "a", "emptydir"), 0o755); err != nil {
		t.Fatal(err)
	}
	mt := time.Date(2021, 1, 2, 3, 4, 6, 0, time.UTC)
	if err := os.Chtimes(filepath.Join(src, "a", "one.txt"), mt, mt); err != nil {
		t.Fatal(err)
	}
	id := backupSrc(t, m, src)

	var buf bytes.Buffer
	if err := WriteZip(context.Background(), m, testRepo, id, "a", &buf); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	dirs := map[string]bool{}
	for _, f := range zr.File {
		if strings.HasSuffix(f.Name, "/") {
			dirs[f.Name] = true
			continue
		}
		rc, _ := f.Open()
		b, _ := io.ReadAll(rc)
		rc.Close()
		got[f.Name] = string(b)
		if f.Name == "a/one.txt" && !f.Modified.Equal(mt) {
			t.Errorf("modtime = %v, want %v", f.Modified, mt)
		}
	}
	if len(got) != len(want) {
		t.Errorf("files = %v", got)
	}
	for p, c := range want {
		if got[p] != c {
			t.Errorf("%s mismatch", p)
		}
	}
	for _, d := range []string{"a/", "a/sub/", "a/emptydir/"} {
		if !dirs[d] {
			t.Errorf("missing dir entry %q (have %v)", d, dirs)
		}
	}
}

// firstWriteCanceler 在第一次 Write 时取消 ctx，并统计写入量。
type firstWriteCanceler struct {
	cancel func()
	n      int
	once   bool
}

func (w *firstWriteCanceler) Write(p []byte) (int, error) {
	if !w.once {
		w.once = true
		w.cancel()
	}
	w.n += len(p)
	return len(p), nil
}

func TestWriteZip_Streams(t *testing.T) {
	m := newManager(t)
	src := t.TempDir()
	const files, size = 8, 512 << 10
	for i := 0; i < files; i++ {
		b := make([]byte, size)
		rand.Read(b) // 不可压缩
		writeFile(t, filepath.Join(src, "d", fmt.Sprintf("f%d.bin", i)), b)
	}
	id := backupSrc(t, m, src)

	// 流式：第一次向 writer 写出数据时，后面的文件还没读；此时取消应使总输出远小于整个压缩包。
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	w := &firstWriteCanceler{cancel: cancel}
	err := WriteZip(ctx, m, testRepo, id, "d", w)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if w.n == 0 || w.n > 2*size {
		t.Errorf("wrote %d bytes before abort, want 0 < n <= %d (full archive ~%d)", w.n, 2*size, files*size)
	}
}
