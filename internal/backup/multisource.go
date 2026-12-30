package backup

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/kopia/kopia/fs"
	"github.com/kopia/kopia/fs/localfs"

	"github.com/huanfeng/starfilesync/internal/store"
)

// 多源任务（store.Task.SourcePaths 非空）：一个任务把若干本机目录和单个文件备份进同一份快照。
// 快照根是一个虚拟目录，其下按原路径分层存放，例如 D:\Develop 与 C:\Users\me\.gitconfig 成为
// D/Develop 与 C/Users/me/.gitconfig。排除规则相对这个虚拟根书写，如 /D/Develop/SDK。

// multiSourceKey 返回多源任务的快照来源标识。用任务 ID 而不是路径，增删来源后历史快照仍然连续。
func multiSourceKey(t store.Task) string { return "sources:" + t.ID }

// SourceSegments 把本机绝对路径拆成虚拟根下的各级名称："C:\Users\me" → [C Users me]，
// "/etc/hosts" → [etc hosts]，"\\nas\share\x" → [nas share x]。根目录 "/" 返回空。
func SourceSegments(p string) []string {
	s := filepath.ToSlash(filepath.Clean(p))
	if len(s) >= 2 && s[1] == ':' {
		s = strings.ToUpper(s[:1]) + "/" + s[2:]
	}
	var out []string
	for _, seg := range strings.Split(s, "/") {
		if seg != "" {
			out = append(out, seg)
		}
	}
	return out
}

// virtualDir 是只存在于内存中的目录。
type virtualDir struct {
	remoteEntry
	children map[string]fs.Entry
}

var _ fs.Directory = (*virtualDir)(nil)

func newVirtualDir(name string) *virtualDir {
	return &virtualDir{remoteEntry: remoteEntry{name: name, mode: remoteDirMode}, children: map[string]fs.Entry{}}
}

func (d *virtualDir) SupportsMultipleIterations() bool { return true }

func (d *virtualDir) Child(_ context.Context, name string) (fs.Entry, error) {
	if e, ok := d.children[name]; ok {
		return e, nil
	}
	return nil, fs.ErrEntryNotFound
}

func (d *virtualDir) Iterate(context.Context) (fs.DirectoryIterator, error) {
	entries := make([]fs.Entry, 0, len(d.children))
	for _, e := range d.children {
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	return fs.StaticIterator(entries, nil), nil
}

// touch 让虚拟目录的修改时间等于其下来源中最新的一个，界面上不会显示成零值时间。
func (d *virtualDir) touch(t time.Time) {
	if t.After(d.modTime) {
		d.modTime = t
	}
}

// renamedDir 改写目录名（盘符根目录的条目名不是单个字母）。
type renamedDir struct {
	fs.Directory
	name string
}

func (d renamedDir) Name() string { return d.name }

// openMultiSource 打开多源任务的虚拟根。不存在或不可访问的来源记入 missing 并跳过，
// 其余来源照常备份；全部不可用时返回错误，不产生快照。
func openMultiSource(paths []string) (root fs.Directory, missing []string, err error) {
	top := newVirtualDir("sources")
	opened := 0
	var firstErr error
	for _, p := range paths {
		segs := SourceSegments(p)
		if len(segs) == 0 {
			return nil, nil, fmt.Errorf("backup: %q cannot be used together with other sources", p)
		}
		entry, oerr := openLocalEntry(p)
		if oerr != nil {
			missing = append(missing, p)
			if firstErr == nil {
				firstErr = oerr
			}
			continue
		}
		dirs := []*virtualDir{top}
		cur := top
		for _, seg := range segs[:len(segs)-1] {
			next, ok := cur.children[seg].(*virtualDir)
			if !ok {
				if _, taken := cur.children[seg]; taken {
					return nil, nil, fmt.Errorf("backup: source %q overlaps another source", p)
				}
				next = newVirtualDir(seg)
				cur.children[seg] = next
			}
			dirs, cur = append(dirs, next), next
		}
		leaf := segs[len(segs)-1]
		if _, taken := cur.children[leaf]; taken {
			return nil, nil, fmt.Errorf("backup: source %q overlaps another source", p)
		}
		if d, ok := entry.(fs.Directory); ok && d.Name() != leaf {
			entry = renamedDir{d, leaf}
		}
		cur.children[leaf] = entry
		for _, d := range dirs {
			d.touch(entry.ModTime())
		}
		opened++
	}
	if opened == 0 {
		if firstErr == nil {
			firstErr = errors.New("no sources")
		}
		return nil, missing, fmt.Errorf("backup: none of the sources is accessible: %w", firstErr)
	}
	return top, missing, nil
}

// openLocalEntry 打开一个本机目录或普通文件，并确认当前可读（目录能列出、文件能打开）。
func openLocalEntry(p string) (fs.Entry, error) {
	// 来源本身是符号链接时跟随：用户指的是链接指向的内容，只存一个链接等于没有备份。
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		// Windows 上部分重解析点无法求值，但本身可以正常访问。
		real = p
	}
	f, err := os.Open(real)
	if err != nil {
		return nil, fmt.Errorf("open source: %w", err)
	}
	f.Close()
	e, err := localfs.NewEntry(real)
	if err != nil {
		return nil, fmt.Errorf("open source %q: %w", p, err)
	}
	switch v := e.(type) {
	case fs.Directory:
		return v, nil
	case fs.File:
		if want := filepath.Base(p); v.Name() != want {
			return renamedFile{v, want}, nil
		}
		return v, nil
	}
	return nil, fmt.Errorf("source %q is neither a directory nor a regular file", p)
}

// renamedFile 让经符号链接找到的文件保留用户填写的名字。
type renamedFile struct {
	fs.File
	name string
}

func (f renamedFile) Name() string { return f.name }
