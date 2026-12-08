package mirror

import (
	"os"
	"path/filepath"
	"slices"
	"sort"
	"testing"
)

func TestGitignoreToRclone(t *testing.T) {
	cases := []struct {
		in   []string
		want []string
	}{
		{[]string{"node_modules"}, []string{"node_modules", "node_modules/"}},
		{[]string{"/build"}, []string{"/build", "/build/"}},
		{[]string{"a/b"}, []string{"/a/b", "/a/b/"}},
		{[]string{"*.tmp"}, []string{"*.tmp", "*.tmp/"}},
		{[]string{"logs/"}, []string{"logs/"}},
		{[]string{"/out/"}, []string{"/out/"}},
		{[]string{"**/foo"}, []string{"foo", "foo/"}},
		{[]string{"**/a/b"}, []string{"/a/b", "/a/b/", "/**/a/b", "/**/a/b/"}},
		{[]string{"  x  ", "", "   ", "# comment", "!keep.tmp"}, []string{"x", "x/"}},
		{[]string{"**/a/b/"}, []string{"/a/b/", "/**/a/b/"}},
		{[]string{"/"}, nil},
	}
	for _, c := range cases {
		if got := gitignoreToRclone(c.in); !slices.Equal(got, c.want) {
			t.Errorf("gitignoreToRclone(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}

// 与备份路径（kopia ignorefs）在同一棵树上的取舍一致。期望值取自对 kopia v0.23.1 ignorefs
// 用相同规则实测的结果（kopia 只能在 backup 等包中调用，这里不能直接对比）。
func TestMirror_ExcludesMatchBackupSemantics(t *testing.T) {
	f := newFixture(t)
	f.options.Excludes = []string{"node_modules", "/build", "a/b", "*.tmp", "logs/", "**/foo"}
	for _, p := range []string{"keep.txt", "x.tmp", "sub/y.tmp", "node_modules/m.js", "sub/node_modules/n.js",
		"build/b.o", "sub/build/c.o", "a/b/f.txt", "sub/a/b/g.txt", "a/bc.txt", "docs/node_modules",
		"logs/x.log", "sub/logs/y.log", "deep/z/foo", "foo"} {
		writeFile(t, f.srcDir, p, "x")
	}
	res := f.run()
	if res.Status != StatusSuccess {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	var got []string
	err := filepath.WalkDir(f.dstDir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(f.dstDir, p)
		got = append(got, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(got)
	want := []string{"a/bc.txt", "keep.txt", "sub/a/b/g.txt", "sub/build/c.o"}
	if !slices.Equal(got, want) {
		t.Errorf("mirrored = %q, want %q (kopia result)", got, want)
	}
}

// 被排除的目录既不复制，目标端同名目录下的独有内容也不被删除。
func TestMirror_ExcludedDirNotDeletedOnTarget(t *testing.T) {
	f := newFixture(t)
	f.options.Excludes = []string{"node_modules", "/build"}
	writeFile(t, f.srcDir, "a.txt", "a")
	writeFile(t, f.srcDir, "node_modules/x", "x")
	writeFile(t, f.srcDir, "build/y", "y")
	writeFile(t, f.dstDir, "build/keep", "keep")
	res := f.run()
	if res.Status != StatusSuccess {
		t.Fatalf("status=%q msg=%q err=%v", res.Status, res.Message, res.Err)
	}
	for _, p := range []string{"node_modules/x", "build/y"} {
		if _, ok := readFile(t, f.dstDir, p); ok {
			t.Errorf("%s copied despite exclude", p)
		}
	}
	if _, ok := readFile(t, f.dstDir, "build/keep"); !ok {
		t.Error("target-only build/keep deleted")
	}
	if _, ok := readFile(t, f.dstDir, "a.txt"); !ok {
		t.Error("a.txt not copied")
	}
}

// `**/a/b` 在 gitignore 中匹配任意深度（含根）下的 a/b。
func TestMirror_DoubleStarPrefixMatchesRoot(t *testing.T) {
	f := newFixture(t)
	writeFile(t, f.srcDir, "keep.txt", "k")
	writeFile(t, f.srcDir, "a/b", "root")
	writeFile(t, f.srcDir, "x/a/b", "deep")
	writeFile(t, f.srcDir, "x/a/c", "other")
	f.options.Excludes = []string{"**/a/b"}
	res := f.run()
	if res.Status != StatusSuccess {
		t.Fatalf("status=%q msg=%s", res.Status, res.Message)
	}
	for _, rel := range []string{"a/b", "x/a/b"} {
		if _, ok := readFile(t, f.dstDir, rel); ok {
			t.Errorf("%s 应被排除", rel)
		}
	}
	for _, rel := range []string{"keep.txt", "x/a/c"} {
		if _, ok := readFile(t, f.dstDir, rel); !ok {
			t.Errorf("%s 应被镜像", rel)
		}
	}
}
