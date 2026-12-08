// Package browse 提供快照的浏览、单文件读取、打包下载与恢复。
//
// 所有入口都先校验 relPath（先于任何仓库访问），再在内部打开仓库；
// 需要长期持有仓库的 OpenFile 把仓库的关闭绑定到返回的 Reader 上，调用方只需 Close 一次。
package browse

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kopia/kopia/fs"
	"github.com/kopia/kopia/repo"
	"github.com/kopia/kopia/repo/manifest"
	"github.com/kopia/kopia/snapshot"
	"github.com/kopia/kopia/snapshot/restore"
	"github.com/kopia/kopia/snapshot/snapshotfs"

	"github.com/huanfeng/wind-filesync/internal/repomgr"
)

// MaxLimit 是 ListDir 单页条数上限。
const MaxLimit = 1000

var (
	// ErrBadPath 表示 relPath 不合法（绝对路径、含 ".."、含 NUL 等）。
	ErrBadPath = errors.New("invalid path")
	// ErrNotFound 表示快照或快照内的路径不存在。
	ErrNotFound = errors.New("not found")
	// ErrNotDir / ErrIsDir 表示条目类型与操作不符。
	ErrNotDir = errors.New("not a directory")
	ErrIsDir  = errors.New("is a directory")
)

// Snapshot 是快照列表中的一项。
type Snapshot struct {
	ID        string
	Source    string // 来源目录（manifest.Source.Path）
	StartTime time.Time
	EndTime   time.Time
	Files     int64
	Bytes     int64
	Partial   bool // 备份时有文件读取失败
}

// Entry 是快照内的一个条目。
type Entry struct {
	Name    string
	Dir     bool
	Size    int64
	ModTime time.Time
	Mode    uint32
}

// splitPath 校验 relPath 并拆成路径元素；根返回空切片。
func splitPath(relPath string) ([]string, error) {
	if strings.ContainsRune(relPath, 0) || strings.HasPrefix(relPath, "/") ||
		strings.HasPrefix(relPath, `\`) || filepath.IsAbs(relPath) || filepath.VolumeName(relPath) != "" {
		return nil, ErrBadPath
	}
	var parts []string
	for _, p := range strings.Split(relPath, "/") {
		switch p {
		case "", ".":
		case "..":
			return nil, ErrBadPath
		default:
			parts = append(parts, p)
		}
	}
	return parts, nil
}

// session 持有一个已打开的仓库和快照内的目标条目。
type session struct {
	rep   repo.Repository
	entry fs.Entry
	name  string // 目标条目名（根为空）
}

func (s *session) close() {
	if s.rep != nil {
		s.rep.Close(context.WithoutCancel(context.Background())) //nolint:errcheck
		s.rep = nil
	}
}

func openEntry(ctx context.Context, m *repomgr.Manager, repoID, snapID, relPath string) (*session, error) {
	parts, err := splitPath(relPath)
	if err != nil {
		return nil, err
	}
	rep, err := m.Open(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("browse: %w", err)
	}
	s := &session{rep: rep}
	man, err := snapshot.LoadSnapshot(ctx, rep, manifest.ID(snapID))
	if err != nil {
		s.close()
		if errors.Is(err, manifest.ErrNotFound) {
			return nil, fmt.Errorf("browse: snapshot %q: %w", snapID, ErrNotFound)
		}
		return nil, fmt.Errorf("browse: load snapshot: %w", err)
	}
	root, err := snapshotfs.SnapshotRoot(rep, man)
	if err != nil {
		s.close()
		return nil, fmt.Errorf("browse: snapshot root: %w", err)
	}
	e, err := nested(ctx, root, parts)
	if err != nil {
		s.close()
		return nil, err
	}
	s.entry = e
	if len(parts) > 0 {
		s.name = parts[len(parts)-1]
	}
	return s, nil
}

func nested(ctx context.Context, cur fs.Entry, parts []string) (fs.Entry, error) {
	for _, p := range parts {
		d, ok := cur.(fs.Directory)
		if !ok {
			return nil, fmt.Errorf("browse: %q: %w", p, ErrNotFound)
		}
		e, err := d.Child(ctx, p)
		if err != nil {
			if errors.Is(err, fs.ErrEntryNotFound) {
				return nil, fmt.Errorf("browse: %q: %w", p, ErrNotFound)
			}
			return nil, fmt.Errorf("browse: read directory: %w", err)
		}
		cur = e
	}
	return cur, nil
}

func toEntry(e fs.Entry) Entry {
	return Entry{Name: e.Name(), Dir: e.IsDir(), Size: e.Size(), ModTime: e.ModTime(), Mode: uint32(e.Mode())}
}

// ListSnapshots 按开始时间降序列出快照；sourcePath 为空表示所有来源。
// 未完成的检查点快照（IncompleteReason 非空）不列出。
func ListSnapshots(ctx context.Context, m *repomgr.Manager, repoID, sourcePath string) ([]Snapshot, error) {
	rep, err := m.Open(ctx, repoID)
	if err != nil {
		return nil, fmt.Errorf("browse: %w", err)
	}
	defer rep.Close(context.WithoutCancel(ctx)) //nolint:errcheck

	var sources []snapshot.SourceInfo
	if sourcePath != "" {
		// 任意主机：先列出全部来源再按路径过滤。
		all, err := snapshot.ListSources(ctx, rep)
		if err != nil {
			return nil, fmt.Errorf("browse: list sources: %w", err)
		}
		for _, si := range all {
			if si.Path == sourcePath {
				sources = append(sources, si)
			}
		}
	} else {
		sources, err = snapshot.ListSources(ctx, rep)
		if err != nil {
			return nil, fmt.Errorf("browse: list sources: %w", err)
		}
	}

	out := []Snapshot{}
	for _, si := range sources {
		mans, err := snapshot.ListSnapshots(ctx, rep, si)
		if err != nil {
			return nil, fmt.Errorf("browse: list snapshots: %w", err)
		}
		for _, man := range mans {
			if man.IncompleteReason != "" {
				continue
			}
			out = append(out, toSnapshot(man))
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].StartTime.After(out[j].StartTime) })
	return out, nil
}

// toSnapshot 汇总清单信息。增量备份时 Stats.TotalFileCount 只计本次处理的文件，
// 因此文件数/字节数优先取根目录汇总（覆盖快照内全部内容）。
func toSnapshot(man *snapshot.Manifest) Snapshot {
	s := Snapshot{
		ID:        string(man.ID),
		Source:    man.Source.Path,
		StartTime: man.StartTime.ToTime(),
		EndTime:   man.EndTime.ToTime(),
		Files:     int64(man.Stats.TotalFileCount),
		Bytes:     man.Stats.TotalFileSize,
		Partial:   man.Stats.ErrorCount+man.Stats.IgnoredErrorCount > 0,
	}
	if man.RootEntry != nil && man.RootEntry.DirSummary != nil {
		ds := man.RootEntry.DirSummary
		s.Files, s.Bytes = ds.TotalFileCount, ds.TotalFileSize
		if ds.FatalErrorCount+ds.IgnoredErrorCount > 0 {
			s.Partial = true
		}
	}
	return s
}

// ListDir 列出快照内目录 relPath 的条目（目录在前，名称升序），返回 [offset, offset+limit) 页与总数。
// limit 小于等于 0 或超过 MaxLimit 时按 MaxLimit 处理。
func ListDir(ctx context.Context, m *repomgr.Manager, repoID, snapID, relPath string, offset, limit int) ([]Entry, int, error) {
	s, err := openEntry(ctx, m, repoID, snapID, relPath)
	if err != nil {
		return nil, 0, err
	}
	defer s.close()
	d, ok := s.entry.(fs.Directory)
	if !ok {
		return nil, 0, fmt.Errorf("browse: %q: %w", relPath, ErrNotDir)
	}
	var all []Entry
	err = fs.IterateEntries(ctx, d, func(_ context.Context, e fs.Entry) error {
		all = append(all, toEntry(e))
		return nil
	})
	if err != nil {
		return nil, 0, fmt.Errorf("browse: read directory: %w", err)
	}
	sort.SliceStable(all, func(i, j int) bool {
		if all[i].Dir != all[j].Dir {
			return all[i].Dir
		}
		return all[i].Name < all[j].Name
	})
	if limit <= 0 || limit > MaxLimit {
		limit = MaxLimit
	}
	if offset < 0 {
		offset = 0
	}
	total := len(all)
	if offset > total {
		offset = total
	}
	end := min(offset+limit, total)
	return all[offset:end], total, nil
}

// fileReader 在关闭时同时关闭底层仓库。
type fileReader struct {
	fs.Reader
	once sync.Once
	s    *session
}

func (r *fileReader) Close() error {
	var err error
	r.once.Do(func() {
		err = r.Reader.Close()
		r.s.close()
	})
	return err
}

// OpenFile 打开快照内的文件用于读取（支持 Seek）。调用方只需 Close 返回的 reader，它会一并释放仓库。
func OpenFile(ctx context.Context, m *repomgr.Manager, repoID, snapID, relPath string) (io.ReadSeekCloser, Entry, error) {
	s, err := openEntry(ctx, m, repoID, snapID, relPath)
	if err != nil {
		return nil, Entry{}, err
	}
	f, ok := s.entry.(fs.File)
	if !ok {
		s.close()
		return nil, Entry{}, fmt.Errorf("browse: %q: %w", relPath, ErrIsDir)
	}
	r, err := f.Open(ctx)
	if err != nil {
		s.close()
		return nil, Entry{}, fmt.Errorf("browse: open file: %w", err)
	}
	return &fileReader{Reader: r, s: s}, toEntry(f), nil
}

// Restore 把快照内 relPath（文件或目录子树）恢复到 destDir；目录恢复的是其内容。
// overwrite 为 false 时遇到已存在的文件会报错且不改动原文件。
func Restore(ctx context.Context, m *repomgr.Manager, repoID, snapID, relPath, destDir string, overwrite bool) (restore.Stats, error) {
	s, err := openEntry(ctx, m, repoID, snapID, relPath)
	if err != nil {
		return restore.Stats{}, err
	}
	defer s.close()

	target := destDir
	if !s.entry.IsDir() {
		// 文件根：目标是 destDir 下的同名文件。
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return restore.Stats{}, fmt.Errorf("browse: create dest: %w", err)
		}
		target = filepath.Join(destDir, s.name)
	}
	out := &restore.FilesystemOutput{
		TargetPath:             target,
		OverwriteFiles:         overwrite,
		OverwriteDirectories:   true,
		IgnorePermissionErrors: true,
	}
	if s.entry.IsDir() {
		if err := os.MkdirAll(destDir, 0o755); err != nil {
			return restore.Stats{}, fmt.Errorf("browse: create dest: %w", err)
		}
	}
	if err := out.Init(ctx); err != nil {
		return restore.Stats{}, fmt.Errorf("browse: init restore: %w", err)
	}

	cancel := make(chan struct{})
	stop := context.AfterFunc(ctx, func() { close(cancel) })
	defer stop()
	stats, err := restore.Entry(ctx, s.rep, out, s.entry, restore.Options{
		Parallel:               4,
		RestoreDirEntryAtDepth: math.MaxInt32, // 默认 0 会把目录当作占位符
		Cancel:                 cancel,
	})
	if err != nil {
		return stats, fmt.Errorf("browse: restore: %w", err)
	}
	return stats, nil
}

// WriteZip 把快照内 relPath 流式打包成 zip 写入 w：每个文件读一块写一块，不缓冲整个压缩包。
// 目录条目以 "/" 结尾；非根路径时压缩包内以该目录名作为顶层目录，根则不加前缀。
func WriteZip(ctx context.Context, m *repomgr.Manager, repoID, snapID, relPath string, w io.Writer) error {
	s, err := openEntry(ctx, m, repoID, snapID, relPath)
	if err != nil {
		return err
	}
	defer s.close()

	zw := zip.NewWriter(w)
	prefix := ""
	if s.name != "" {
		prefix = s.name
	}
	if err := zipEntry(ctx, zw, s.entry, prefix); err != nil {
		return err
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("browse: finish zip: %w", err)
	}
	return nil
}

func zipEntry(ctx context.Context, zw *zip.Writer, e fs.Entry, name string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("browse: zip: %w", err)
	}
	switch v := e.(type) {
	case fs.Directory:
		if name != "" {
			if _, err := zw.CreateHeader(&zip.FileHeader{Name: name + "/", Method: zip.Store, Modified: e.ModTime()}); err != nil {
				return fmt.Errorf("browse: zip: %w", err)
			}
		}
		return fs.IterateEntries(ctx, v, func(ctx context.Context, c fs.Entry) error {
			return zipEntry(ctx, zw, c, path.Join(name, c.Name()))
		})
	case fs.File:
		fh := &zip.FileHeader{Name: name, Method: zip.Deflate, Modified: e.ModTime()}
		fh.SetMode(e.Mode())
		dst, err := zw.CreateHeader(fh)
		if err != nil {
			return fmt.Errorf("browse: zip: %w", err)
		}
		r, err := v.Open(ctx)
		if err != nil {
			return fmt.Errorf("browse: zip: open %q: %w", name, err)
		}
		defer r.Close() //nolint:errcheck
		if _, err := io.Copy(dst, &ctxReader{ctx: ctx, r: r}); err != nil {
			return fmt.Errorf("browse: zip: write %q: %w", name, err)
		}
	}
	// 符号链接等其它类型不打包。
	return nil
}

// ctxReader 在每次读取前检查 ctx，使取消能在文件中途生效。
type ctxReader struct {
	ctx context.Context
	r   io.Reader
}

func (c *ctxReader) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	return c.r.Read(p)
}
