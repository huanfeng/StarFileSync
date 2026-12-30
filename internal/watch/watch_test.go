package watch

import (
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
)

// startWatcher 启动监听并等待初始遍历完成（通过写探针文件直到触发一次来确认监听已生效）。
func startWatcher(t *testing.T, root string, excludes []string, debounce time.Duration) (*Watcher, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	w, err := New(root, excludes, debounce, func() { n.Add(1) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return w, &n
}

// ready 反复写探针文件直到监听触发，然后等待静默，使后续计数从 0 开始。
func ready(t *testing.T, root string, n *atomic.Int32, debounce time.Duration) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for i := 0; n.Load() == 0; i++ {
		if time.Now().After(deadline) {
			t.Fatal("watcher never became ready")
		}
		os.WriteFile(filepath.Join(root, "probe"), []byte(fmt.Sprint(i)), 0o644)
		time.Sleep(debounce * 2) // 间隔大于去抖时间，否则触发会被不断推迟
	}
	time.Sleep(debounce * 3)
	n.Store(0)
}

func waitFire(t *testing.T, n *atomic.Int32, want int32) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for n.Load() < want {
		if time.Now().After(deadline) {
			t.Fatalf("fires = %d, want >= %d", n.Load(), want)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestWatch_FiresAfterDebounce(t *testing.T) {
	root := t.TempDir()
	_, n := startWatcher(t, root, nil, 200*time.Millisecond)
	ready(t, root, n, 200*time.Millisecond)

	start := time.Now()
	os.WriteFile(filepath.Join(root, "a.txt"), []byte("x"), 0o644)
	waitFire(t, n, 1)
	if d := time.Since(start); d < 150*time.Millisecond {
		t.Errorf("fired after %v, want >= ~200ms", d)
	}
	time.Sleep(500 * time.Millisecond)
	if got := n.Load(); got != 1 {
		t.Errorf("fires = %d, want 1", got)
	}
}

func TestWatch_DebounceCoalesces(t *testing.T) {
	root := t.TempDir()
	_, n := startWatcher(t, root, nil, 300*time.Millisecond)
	ready(t, root, n, 300*time.Millisecond)

	for i := 0; i < 500; i++ {
		os.WriteFile(filepath.Join(root, fmt.Sprintf("f%d", i)), []byte("x"), 0o644)
	}
	waitFire(t, n, 1)
	time.Sleep(800 * time.Millisecond)
	if got := n.Load(); got != 1 {
		t.Errorf("fires = %d, want 1", got)
	}
}

func TestWatch_NewSubdirWatched(t *testing.T) {
	root := t.TempDir()
	_, n := startWatcher(t, root, nil, 100*time.Millisecond)
	ready(t, root, n, 100*time.Millisecond)

	sub := filepath.Join(root, "a", "b")
	os.MkdirAll(sub, 0o755)
	waitFire(t, n, 1)
	time.Sleep(400 * time.Millisecond) // 等新目录的监听加好
	n.Store(0)
	os.WriteFile(filepath.Join(sub, "deep.txt"), []byte("x"), 0o644)
	waitFire(t, n, 1)
}

func TestWatch_ExcludesIgnored(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "node_modules", "x"), 0o755)
	os.MkdirAll(filepath.Join(root, "keep"), 0o755)
	_, n := startWatcher(t, root, []string{"node_modules/", "*.tmp"}, 100*time.Millisecond)
	ready(t, root, n, 100*time.Millisecond)

	os.WriteFile(filepath.Join(root, "node_modules", "x", "f"), []byte("x"), 0o644)
	os.WriteFile(filepath.Join(root, "keep", "a.tmp"), []byte("x"), 0o644)
	os.MkdirAll(filepath.Join(root, ".starfilesync-trash", "d"), 0o755)
	time.Sleep(600 * time.Millisecond)
	if got := n.Load(); got != 0 {
		t.Fatalf("excluded changes fired %d times", got)
	}
	os.WriteFile(filepath.Join(root, "keep", "a.txt"), []byte("x"), 0o644)
	waitFire(t, n, 1)
}

func TestWatch_DegradedOnLimit(t *testing.T) {
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "sub"), 0o755)
	var deg atomic.Int32
	w, err := newWatcher(root, nil, 50*time.Millisecond, func() {}, func(b bool) {
		if b {
			deg.Add(1)
		}
	}, func(_ *fsnotify.Watcher, dir string) error {
		return &os.PathError{Op: "add", Path: dir, Err: syscall.ENOSPC}
	})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	deadline := time.Now().Add(3 * time.Second)
	for deg.Load() == 0 {
		if time.Now().After(deadline) {
			t.Fatal("onDegraded(true) not called")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	if got := deg.Load(); got != 1 {
		t.Errorf("onDegraded called %d times, want 1", got)
	}
}

func TestMatchExcluded(t *testing.T) {
	cases := []struct {
		pats []string
		path string
		dir  bool
		want bool
	}{
		{[]string{"*.log"}, "a/b/x.log", false, true},
		{[]string{"build/"}, "build/out.o", false, true},
		{[]string{"build/"}, "build", false, false}, // 同名普通文件不是目录
		{[]string{"/top"}, "sub/top", false, false},
		{[]string{"/top"}, "top/x", false, true},
		{[]string{"a/b"}, "a/b/c", false, true},
		{[]string{"**/cache"}, "x/cache/y", false, true},
		{[]string{"*.log", "!keep.log"}, "keep.log", false, false},
		{[]string{"*.log", "!keep.log"}, "other.log", false, true},
		{[]string{"*.tmp"}, "a.txt", false, false},
	}
	for _, c := range cases {
		segs := splitSlash(c.path)
		if got := matchExcluded(parsePatterns(c.pats), segs, c.dir); got != c.want {
			t.Errorf("%v %q dir=%v: got %v want %v", c.pats, c.path, c.dir, got, c.want)
		}
	}
}

func splitSlash(p string) []string {
	var out []string
	cur := ""
	for _, r := range p {
		if r == '/' {
			out = append(out, cur)
			cur = ""
		} else {
			cur += string(r)
		}
	}
	return append(out, cur)
}
