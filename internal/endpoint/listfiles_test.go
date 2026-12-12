package endpoint

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/walk"
)

func writeFile(t *testing.T, p, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func filesFixture(t *testing.T) (Endpoint, string) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "b.txt"), "12345")
	writeFile(t, filepath.Join(dir, "a.txt"), "123")
	writeFile(t, filepath.Join(dir, "sub", "c.txt"), "1234567")
	writeFile(t, filepath.Join(dir, "sub", "deep", "d.txt"), "1")
	return Endpoint{ID: "1", Name: "l", Kind: KindLocal, Path: dir}, dir
}

func paths(l FileListing) []string {
	var p []string
	for _, e := range l.Entries {
		p = append(p, e.Path)
	}
	return p
}

func eq(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestListFiles_NonRecursive(t *testing.T) {
	e, _ := filesFixture(t)
	l, err := ListFiles(context.Background(), e, "", false, 100)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"a.txt", "b.txt", "sub"}; !eq(paths(l), want) {
		t.Fatalf("paths = %v", paths(l))
	}
	if l.TotalFiles != 2 || l.TotalDirs != 1 || l.TotalBytes != 8 || l.Truncated {
		t.Fatalf("totals: %+v", l)
	}
	if !l.Entries[2].IsDir || l.Entries[2].Size != 0 || l.Entries[0].Name != "a.txt" || l.Entries[0].ModTime == nil {
		t.Fatalf("entries: %+v", l.Entries)
	}
}

func TestListFiles_RecursiveSortedAndSub(t *testing.T) {
	e, _ := filesFixture(t)
	l, err := ListFiles(context.Background(), e, "", true, 100)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"a.txt", "b.txt", "sub", "sub/c.txt", "sub/deep", "sub/deep/d.txt"}
	if !eq(paths(l), want) || !sort.StringsAreSorted(paths(l)) {
		t.Fatalf("paths = %v", paths(l))
	}
	if l.TotalFiles != 4 || l.TotalDirs != 2 || l.TotalBytes != 16 {
		t.Fatalf("totals: %+v", l)
	}
	if l.Entries[3].Name != "c.txt" {
		t.Fatalf("name: %+v", l.Entries[3])
	}
	l, err = ListFiles(context.Background(), e, "sub", true, 100)
	if err != nil || !eq(paths(l), []string{"c.txt", "deep", "deep/d.txt"}) {
		t.Fatalf("sub: %v %v", paths(l), err)
	}
}

func TestListFiles_LimitTotalsEverything(t *testing.T) {
	dir := t.TempDir()
	for i := 0; i < 2500; i++ {
		writeFile(t, filepath.Join(dir, fmt.Sprintf("f%05d.bin", i)), "xy")
	}
	e := Endpoint{ID: "1", Name: "l", Kind: KindLocal, Path: dir}
	l, err := ListFiles(context.Background(), e, "", true, 100)
	if err != nil {
		t.Fatal(err)
	}
	if len(l.Entries) != 100 || !l.Truncated || l.TotalFiles != 2500 || l.TotalBytes != 5000 {
		t.Fatalf("got %d entries, %+v", len(l.Entries), l)
	}
	if l.Entries[0].Path != "f00000.bin" || l.Entries[99].Path != "f00099.bin" {
		t.Fatalf("not smallest 100: %s .. %s", l.Entries[0].Path, l.Entries[99].Path)
	}
	l, err = ListFiles(context.Background(), e, "", true, 0)
	if err != nil || len(l.Entries) != 0 || l.TotalFiles != 2500 {
		t.Fatalf("limit 0: %+v %v", l, err)
	}
}

func TestListFiles_Missing(t *testing.T) {
	e, _ := filesFixture(t)
	if _, err := ListFiles(context.Background(), e, "nope", true, 10); !errors.Is(err, ErrDirNotFound) {
		t.Fatalf("err = %v", err)
	}
}

// stubObj 是只实现 Remote/Size/ModTime 的桩对象，记录 ModTime 调用。
type stubObj struct {
	fs.Object
	remote string
	calls  map[string]int
}

func (o stubObj) Remote() string { return o.remote }
func (o stubObj) Size() int64    { return 1 }
func (o stubObj) ModTime(context.Context) time.Time {
	o.calls[o.remote]++
	return time.Unix(1700000000, 0)
}

// ModTime 在 s3 等后端可能每次发一个 HEAD：只对最终返回的条目取 ModTime，
// 且列举时启用 UseServerModTime（s3 直接用列举得到的 LastModified）。
func TestListFiles_ModTimeOnlyForReturnedEntries(t *testing.T) {
	calls := map[string]int{}
	old := listR
	t.Cleanup(func() { listR = old })
	var serverModTime bool
	listR = func(ctx context.Context, _ fs.Fs, _ string, _ bool, _ int, _ walk.ListType, fn fs.ListRCallback) error {
		serverModTime = fs.GetConfig(ctx).UseServerModTime
		var entries fs.DirEntries
		for i := 9; i >= 0; i-- { // 倒序：每个条目都会先进堆再被挤出
			entries = append(entries, stubObj{remote: fmt.Sprintf("f%d", i), calls: calls})
		}
		return fn(entries)
	}
	e, _ := filesFixture(t)
	l, err := ListFiles(context.Background(), e, "", true, 3)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"f0", "f1", "f2"}; !eq(paths(l), want) {
		t.Fatalf("paths = %v", paths(l))
	}
	if l.TotalFiles != 10 || l.TotalBytes != 10 || l.Entries[0].ModTime == nil {
		t.Fatalf("listing = %+v", l)
	}
	for p, n := range calls {
		if p > "f2" || n != 1 {
			t.Errorf("ModTime(%s) called %d times; want only f0..f2 once each", p, n)
		}
	}
	if !serverModTime {
		t.Error("UseServerModTime not set on listing ctx")
	}
}
