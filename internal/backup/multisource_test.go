package backup

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/huanfeng/starfilesync/internal/config"
	"github.com/huanfeng/starfilesync/internal/repomgr"
	"github.com/huanfeng/starfilesync/internal/store"
)

func multiTask(paths ...string) store.Task {
	return store.Task{ID: "t1", Name: "t", SourcePaths: paths, TargetRepoIDs: []string{testRepo}, Enabled: true}
}

func TestSourceSegments(t *testing.T) {
	for in, want := range map[string]string{
		"/etc/hosts": "etc|hosts", "/": "", "/a/b/": "a|b", "d:/Develop": "D|Develop", "C:/Users/me/.gitconfig": "C|Users|me|.gitconfig",
	} {
		if got := strings.Join(SourceSegments(in), "|"); got != want {
			t.Errorf("%q -> %q, want %q", in, got, want)
		}
	}
}

func TestMultiSource_DirsAndFilesInOneSnapshot(t *testing.T) {
	m := newManager(t)
	base := t.TempDir()
	writeFile(t, filepath.Join(base, "dev", "main.go"), "package main")
	writeFile(t, filepath.Join(base, "dev", "sdk", "big.bin"), "x")
	writeFile(t, filepath.Join(base, "dev", "app", ".gradle", "s"), "x")
	writeFile(t, filepath.Join(base, "home", ".gitconfig"), "[user]")
	writeFile(t, filepath.Join(base, "home", "other.txt"), "not selected")
	rel := strings.Join(SourceSegments(base), "/")

	tk := multiTask(filepath.Join(base, "dev"), filepath.Join(base, "home", ".gitconfig"))
	tk.Excludes = []string{"/" + rel + "/dev/sdk", "/" + rel + "/dev/**/.gradle"}
	res := Run(context.Background(), m, tk, testRepo, nil)
	if res.Status != StatusSuccess {
		t.Fatalf("status = %q %s, err = %v", res.Status, res.Message, res.Err)
	}
	mans := listSnapshots(t, m, "sources:t1")
	if len(mans) != 1 {
		t.Fatalf("snapshots = %d", len(mans))
	}
	var got []string
	for p := range snapshotFiles(t, openRepo(t, m), mans[0]) {
		got = append(got, p)
	}
	slices.Sort(got)
	want := []string{rel + "/dev/main.go", rel + "/home/.gitconfig"}
	if !slices.Equal(got, want) {
		t.Fatalf("files = %v, want %v", got, want)
	}

	// 没有变化时第二次运行应命中缓存，不重新读取文件。
	var last Progress
	if res = Run(context.Background(), m, tk, testRepo, func(p Progress) { last = p }); res.Status != StatusSuccess {
		t.Fatalf("second run: %q %v", res.Status, res.Err)
	}
	if last.HashedFiles != 0 {
		t.Errorf("unchanged files were hashed again: %d", last.HashedFiles)
	}
	if res.Files != 2 {
		t.Errorf("Files = %d, want 2", res.Files)
	}
}

func TestMultiSource_MissingSourceIsPartial(t *testing.T) {
	m := newManager(t)
	base := t.TempDir()
	writeFile(t, filepath.Join(base, "a", "1.txt"), "1")
	gone := filepath.Join(base, "gone")

	res := Run(context.Background(), m, multiTask(filepath.Join(base, "a"), gone), testRepo, nil)
	if res.Status != StatusPartial || !slices.Contains(res.FailedPaths, gone) || !strings.Contains(res.Message, gone) {
		t.Fatalf("res = %+v", res)
	}
	if n := len(listSnapshots(t, m, "sources:t1")); n != 1 {
		t.Fatalf("snapshots = %d, want 1", n)
	}

	res = Run(context.Background(), m, multiTask(gone), testRepo, nil)
	if res.Status != StatusFailed {
		t.Fatalf("all sources missing: status = %q", res.Status)
	}
	if n := len(listSnapshots(t, m, "sources:t1")); n != 1 {
		t.Fatalf("a snapshot was saved although every source was missing")
	}
}

func TestVerify_DetectsDamage(t *testing.T) {
	ctx := context.Background()
	m := newManager(t)
	src := t.TempDir()
	writeFile(t, filepath.Join(src, "a.txt"), strings.Repeat("hello ", 5000))
	if res := Run(ctx, m, task(src), testRepo, nil); res.Status != StatusSuccess {
		t.Fatalf("backup: %+v", res)
	}
	res, err := Verify(ctx, m, testRepo, 100)
	if err != nil || len(res.Errors) != 0 || res.Snapshots != 1 || res.ReadFiles != 1 {
		t.Fatalf("healthy repo: %+v, %v", res, err)
	}

	// 损坏一个数据块（p 开头的 pack）：不改长度，只翻转内容。
	ep, err := curStore.Load().GetEndpoint(ctx, "ep1")
	if err != nil {
		t.Fatal(err)
	}
	damaged := 0
	err = filepath.Walk(filepath.Join(ep.Path, "b"), func(p string, fi os.FileInfo, err error) error {
		if err != nil || fi.IsDir() || !strings.HasPrefix(filepath.Base(filepath.Dir(filepath.Dir(p))), "p") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for i := range b {
			b[i] ^= 0xff
		}
		damaged++
		return os.WriteFile(p, b, 0o600)
	})
	if err != nil || damaged == 0 {
		t.Fatalf("damage packs: n=%d err=%v", damaged, err)
	}
	// 用新的 Manager（空缓存）打开，保证读到的是损坏后的数据。
	res, err = Verify(ctx, freshCache(t), "r-fresh", 100)
	if err != nil || len(res.Errors) == 0 {
		t.Fatalf("damage not reported: %+v, %v", res, err)
	}
}

// freshCache 用新的数据目录（没有 kopia 本地缓存）把同一仓库再连接一次，ID 为 r-fresh。
func freshCache(t *testing.T) *repomgr.Manager {
	t.Helper()
	ctx := context.Background()
	m := repomgr.New(config.Config{DataDir: t.TempDir(), NodeName: testNode}, curStore.Load())
	rp, err := curStore.Load().GetRepo(ctx, testRepo)
	if err != nil {
		t.Fatal(err)
	}
	rp.ID, rp.Name = "r-fresh", "fresh"
	if err := m.Connect(ctx, rp); err != nil {
		t.Fatalf("Connect: %v", err)
	}
	return m
}
