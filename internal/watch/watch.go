// Package watch 监听本机目录树的变化，经过去抖后调用回调。
//
// 只用于本机源。监听数达到系统上限（ENOSPC/EMFILE）或内核事件队列溢出时，
// 调用 onDegraded(true)，由调用方改用定期扫描；该状态保持到 Watcher 被重新创建。
package watch

import (
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/fsnotify/fsnotify"
)

// trashDir 是镜像回收站目录名，其下的变化永远忽略。
const trashDir = ".starfilesync-trash"

// maxWaitFactor：持续有变化时，最迟在 debounce*maxWaitFactor 后也要触发一次，避免永远不触发。
const maxWaitFactor = 10

// Watcher 递归监听一个目录树。
type Watcher struct {
	root     string
	excludes []pattern
	debounce time.Duration
	onFire   func()
	onDeg    func(bool)
	fsw      *fsnotify.Watcher
	add      func(w *fsnotify.Watcher, dir string) error // 测试可替换

	done      chan struct{}
	wg        sync.WaitGroup
	closeOnce sync.Once
	degOnce   sync.Once
}

// New 开始监听 root。目录遍历与加监听在后台进行，不阻塞调用方；回调只在后台 goroutine 中调用。
// excludes 为 gitignore 风格；被排除的路径不加监听，其中的变化也不触发。
func New(root string, excludes []string, debounce time.Duration, onFire func(), onDegraded func(bool)) (*Watcher, error) {
	return newWatcher(root, excludes, debounce, onFire, onDegraded, func(w *fsnotify.Watcher, dir string) error { return w.Add(dir) })
}

func newWatcher(root string, excludes []string, debounce time.Duration, onFire func(), onDegraded func(bool),
	add func(*fsnotify.Watcher, string) error) (*Watcher, error) {
	root = filepath.Clean(root)
	if fi, err := os.Stat(root); err != nil {
		return nil, err
	} else if !fi.IsDir() {
		return nil, errors.New("watch: not a directory: " + root)
	}
	fsw, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, err
	}
	if onDegraded == nil {
		onDegraded = func(bool) {}
	}
	w := &Watcher{root: root, excludes: parsePatterns(excludes), debounce: debounce,
		onFire: onFire, onDeg: onDegraded, fsw: fsw, add: add, done: make(chan struct{})}
	w.wg.Add(2)
	go func() { defer w.wg.Done(); w.addTree(root) }()
	go func() { defer w.wg.Done(); w.loop() }()
	return w, nil
}

// Close 停止监听并等待后台 goroutine 退出。
func (w *Watcher) Close() error {
	var err error
	w.closeOnce.Do(func() {
		close(w.done)
		err = w.fsw.Close()
		w.wg.Wait()
	})
	return err
}

func (w *Watcher) degrade(why error) {
	w.degOnce.Do(func() {
		slog.Warn("watch: degraded", "root", w.root, "reason", why)
		w.onDeg(true)
	})
}

// addTree 给 dir 及其所有未被排除的子目录加监听。
func (w *Watcher) addTree(dir string) {
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		select {
		case <-w.done:
			return filepath.SkipAll
		default:
		}
		if err != nil {
			if d != nil && d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.IsDir() {
			return nil
		}
		if p != w.root && w.ignored(p, true) {
			return filepath.SkipDir
		}
		if err := w.add(w.fsw, p); err != nil {
			if errors.Is(err, syscall.ENOSPC) || errors.Is(err, syscall.EMFILE) {
				w.degrade(err)
				return filepath.SkipAll
			}
			// 目录在遍历期间被删除等：忽略，其变化会由事件触发
			slog.Debug("watch: add failed", "dir", p, "err", err)
		}
		return nil
	})
}

func (w *Watcher) loop() {
	var timer *time.Timer
	var tc <-chan time.Time
	var first time.Time // 本轮去抖中第一个事件的时间
	stop := func() {
		if timer != nil {
			timer.Stop()
		}
	}
	defer stop()
	for {
		select {
		case <-w.done:
			return
		case err, ok := <-w.fsw.Errors:
			if !ok {
				return
			}
			if errors.Is(err, fsnotify.ErrEventOverflow) {
				w.degrade(err)
			} else {
				slog.Warn("watch: error", "root", w.root, "err", err)
			}
		case ev, ok := <-w.fsw.Events:
			if !ok {
				return
			}
			if ev.Op == fsnotify.Chmod {
				continue
			}
			isDir := false
			if ev.Has(fsnotify.Create) {
				if fi, err := os.Lstat(ev.Name); err == nil && fi.IsDir() {
					isDir = true
				}
			}
			if w.ignored(ev.Name, isDir) {
				continue
			}
			if isDir {
				// 新目录：补加监听（其中已先于监听创建的文件，由本次 Create 事件触发的扫描覆盖）
				w.wg.Add(1)
				go func(p string) { defer w.wg.Done(); w.addTree(p) }(ev.Name)
			}
			now := time.Now()
			if tc == nil {
				first = now
			}
			d := w.debounce
			if limit := w.debounce*maxWaitFactor - now.Sub(first); limit < d {
				d = max(limit, 0)
			}
			stop()
			timer = time.NewTimer(d)
			tc = timer.C
		case <-tc:
			tc = nil
			w.onFire()
		}
	}
}

// ignored 判断路径是否应被忽略。拿不准时返回 false（多触发无害，漏触发不可接受）。
func (w *Watcher) ignored(p string, isDir bool) bool {
	rel, err := filepath.Rel(w.root, p)
	if err != nil || rel == "." {
		return false
	}
	rel = filepath.ToSlash(rel)
	segs := strings.Split(rel, "/")
	for _, s := range segs {
		if s == trashDir {
			return true
		}
	}
	if !isDir {
		if fi, err := os.Lstat(p); err == nil && fi.IsDir() {
			isDir = true
		}
	}
	return matchExcluded(w.excludes, segs, isDir)
}

type pattern struct {
	glob     string
	negate   bool
	dirOnly  bool
	anchored bool // 含 "/"：匹配相对根的完整路径；否则匹配任一层的名字
}

func parsePatterns(lines []string) []pattern {
	var out []pattern
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		var p pattern
		if strings.HasPrefix(l, "!") {
			p.negate, l = true, l[1:]
		}
		if strings.HasSuffix(l, "/") {
			p.dirOnly, l = true, strings.TrimRight(l, "/")
		}
		for strings.HasPrefix(l, "**/") {
			l = l[3:]
		}
		if strings.HasPrefix(l, "/") {
			p.anchored, l = true, strings.TrimLeft(l, "/")
		} else if strings.Contains(l, "/") {
			p.anchored = true
		}
		if l == "" {
			continue
		}
		p.glob = l
		out = append(out, p)
	}
	return out
}

// matchExcluded 按 gitignore 语义（后者覆盖前者）判断路径是否被排除；祖先目录被排除则整体被排除。
func matchExcluded(pats []pattern, segs []string, isDir bool) bool {
	for i := range segs {
		last := i == len(segs)-1
		dir := !last || isDir
		prefix := strings.Join(segs[:i+1], "/")
		excluded := false
		for _, p := range pats {
			if p.dirOnly && !dir {
				continue
			}
			target := segs[i]
			if p.anchored {
				target = prefix
			}
			if ok, _ := path.Match(p.glob, target); ok {
				excluded = !p.negate
			}
		}
		if excluded {
			return true
		}
	}
	return false
}
