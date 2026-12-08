package api

import (
	"errors"
	"mime"
	"net/http"
	"path"
	"path/filepath"
	"time"

	"github.com/huanfeng/wind-filesync/internal/backup"
	"github.com/huanfeng/wind-filesync/internal/browse"
	"github.com/huanfeng/wind-filesync/internal/store"
)

type snapshotDTO struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	StartTime time.Time `json:"startTime"`
	EndTime   time.Time `json:"endTime"`
	Files     int64     `json:"files"`
	Bytes     int64     `json:"bytes"`
	Partial   bool      `json:"partial"`
}

type entryDTO struct {
	Name    string    `json:"name"`
	Dir     bool      `json:"dir"`
	Size    int64     `json:"size"`
	ModTime time.Time `json:"modTime"`
	Mode    uint32    `json:"mode"`
}

func (s *Server) listSnapshots(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.repo(w, r); !ok {
		return
	}
	source := r.URL.Query().Get("source")
	if id := r.URL.Query().Get("task"); id != "" {
		// 按任务筛选：源键由服务端计算（远端源为 "<端点ID>:/<子路径>"），优先于 source。
		t, err := s.d.Store.GetTask(r.Context(), id)
		if errors.Is(err, store.ErrNotFound) {
			writeErr(w, badf("task %q does not exist", id))
			return
		}
		if err != nil {
			writeErr(w, err)
			return
		}
		if source, err = backup.TaskSourceKey(r.Context(), s.d.Repos, t); err != nil {
			writeErr(w, err)
			return
		}
	}
	snaps, err := browse.ListSnapshots(r.Context(), s.d.Repos, r.PathValue("id"), source)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]snapshotDTO, 0, len(snaps))
	for _, x := range snaps {
		out = append(out, snapshotDTO{x.ID, x.Source, x.StartTime, x.EndTime, x.Files, x.Bytes, x.Partial})
	}
	writeJSON(w, 200, out)
}

func (s *Server) lsSnapshot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.repo(w, r); !ok {
		return
	}
	offset, err := intParam(r, "offset", 0, 0)
	var limit int
	if err == nil {
		limit, err = intParam(r, "limit", 200, browse.MaxLimit)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	entries, total, err := browse.ListDir(r.Context(), s.d.Repos, r.PathValue("id"), r.PathValue("snap"), r.URL.Query().Get("path"), offset, limit)
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]entryDTO, 0, len(entries))
	for _, e := range entries {
		out = append(out, entryDTO{e.Name, e.Dir, e.Size, e.ModTime, e.Mode})
	}
	writeJSON(w, 200, map[string]any{"entries": out, "total": total})
}

// fileSnapshot 下载单个文件，支持 Range。
func (s *Server) fileSnapshot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.repo(w, r); !ok {
		return
	}
	rc, e, err := browse.OpenFile(r.Context(), s.d.Repos, r.PathValue("id"), r.PathValue("snap"), r.URL.Query().Get("path"))
	if err != nil {
		writeErr(w, err)
		return
	}
	defer rc.Close()
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": e.Name}))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, e.Name, e.ModTime, rc)
}

// zipSnapshot 流式打包下载文件或目录。响应头发出后出错只能中断连接。
func (s *Server) zipSnapshot(w http.ResponseWriter, r *http.Request) {
	rp, ok := s.repo(w, r)
	if !ok {
		return
	}
	rel := r.URL.Query().Get("path")
	name := path.Base(filepath.ToSlash(rel))
	if rel == "" || name == "." || name == "/" {
		name = rp.Name + "-" + r.PathValue("snap")
	}
	// 头部延迟到第一次写出时才发送：路径不存在等错误仍能返回正常的错误状态码。
	lw := &lazyHeaderWriter{w: w, header: func(h http.Header) {
		h.Set("Content-Type", "application/zip")
		h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name + ".zip"}))
	}}
	if err := browse.WriteZip(r.Context(), s.d.Repos, rp.ID, r.PathValue("snap"), rel, lw); err != nil {
		if !lw.started {
			writeErr(w, err)
			return
		}
		panic(http.ErrAbortHandler) // 已开始写出，中断连接让客户端发现下载不完整
	}
	if !lw.started { // 空压缩包也要有响应头
		lw.Write(nil)
	}
}

type lazyHeaderWriter struct {
	w       http.ResponseWriter
	header  func(http.Header)
	started bool
}

func (l *lazyHeaderWriter) Write(p []byte) (int, error) {
	if !l.started {
		l.started = true
		l.header(l.w.Header())
	}
	return l.w.Write(p)
}

type restoreReq struct {
	Path      string `json:"path"`
	DestDir   string `json:"destDir"`
	Overwrite bool   `json:"overwrite"`
}

func (s *Server) restoreSnapshot(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.repo(w, r); !ok {
		return
	}
	var req restoreReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if !filepath.IsAbs(req.DestDir) {
		writeErr(w, badf("destDir must be an absolute path"))
		return
	}
	st, err := browse.Restore(r.Context(), s.d.Repos, r.PathValue("id"), r.PathValue("snap"), req.Path, filepath.Clean(req.DestDir), req.Overwrite)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{
		"ok": true, "files": st.RestoredFileCount, "dirs": st.RestoredDirCount, "bytes": st.RestoredTotalFileSize,
	})
}
