package endpoint

import (
	"container/heap"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/rclone/rclone/fs"
	"github.com/rclone/rclone/fs/walk"
)

// FileEntry 是文件列表中的一项；Path 相对列举的 sub，用 "/" 分隔。
type FileEntry struct {
	Path    string     `json:"path"`
	Name    string     `json:"name"`
	Size    int64      `json:"size"`
	ModTime *time.Time `json:"modTime"`
	IsDir   bool       `json:"isDir"`
}

// FileListing 是 ListFiles 的结果。Entries 最多 limit 项（按 Path 升序，取字典序最小的
// limit 项）；Total* 统计遍历到的全部内容，不受 limit 限制。
type FileListing struct {
	Entries    []FileEntry
	Truncated  bool
	TotalFiles int64
	TotalDirs  int64
	TotalBytes int64
}

// entryHeap 是按 Path 的大顶堆：堆顶是当前保留项中最大的，用于在有界内存下保留最小的 limit 项。
type entryHeap []FileEntry

func (h entryHeap) Len() int           { return len(h) }
func (h entryHeap) Less(i, j int) bool { return h[i].Path > h[j].Path }
func (h entryHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *entryHeap) Push(x any)        { *h = append(*h, x.(FileEntry)) }
func (h *entryHeap) Pop() any {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

// ListFiles 流式遍历端点下 sub（相对 e.Path）的文件与目录。recursive 为 false 时只列直接子项。
// 内存只与 limit 有关（limit<=0 视为 0，即只统计不返回条目）。
// 目录不存在时错误满足 errors.Is(err, ErrDirNotFound)；其它失败（含 ctx 超时）返回错误的同时
// 仍返回已统计到的部分结果。
func ListFiles(ctx context.Context, e Endpoint, sub string, recursive bool, limit int) (FileListing, error) {
	var res FileListing
	if limit < 0 {
		limit = 0
	}
	f, err := NewFs(ctx, e, sub)
	if err != nil {
		return res, err
	}
	maxLevel := 1
	if recursive {
		maxLevel = -1
	}
	h := &entryHeap{}
	err = walk.ListR(ctx, f, "", true, maxLevel, walk.ListAll, func(entries fs.DirEntries) error {
		for _, en := range entries {
			fe := FileEntry{Path: en.Remote(), Size: 0}
			if _, ok := en.(fs.Directory); ok {
				fe.IsDir = true
				res.TotalDirs++
			} else {
				fe.Size = en.Size()
				res.TotalFiles++
				res.TotalBytes += fe.Size
			}
			if mt := en.ModTime(ctx); !mt.IsZero() {
				fe.ModTime = &mt
			}
			fe.Name = fe.Path
			for i := len(fe.Path) - 1; i >= 0; i-- {
				if fe.Path[i] == '/' {
					fe.Name = fe.Path[i+1:]
					break
				}
			}
			switch {
			case h.Len() < limit:
				heap.Push(h, fe)
			case limit > 0 && fe.Path < (*h)[0].Path:
				(*h)[0] = fe
				heap.Fix(h, 0)
			}
		}
		return nil
	})
	// 取出堆内容并升序排列
	res.Entries = make([]FileEntry, h.Len())
	for i := len(res.Entries) - 1; i >= 0; i-- {
		res.Entries[i] = heap.Pop(h).(FileEntry)
	}
	res.Truncated = res.TotalFiles+res.TotalDirs > int64(len(res.Entries))
	if err != nil {
		if errors.Is(err, fs.ErrorDirNotFound) {
			return res, fmt.Errorf("%w: %w", ErrDirNotFound, err)
		}
		return res, fmt.Errorf("endpoint %q: list files: %w", e.Name, err)
	}
	return res, nil
}
