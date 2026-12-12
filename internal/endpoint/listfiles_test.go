package endpoint

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"testing"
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
