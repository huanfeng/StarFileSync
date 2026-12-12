package api

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

const (
	filesTimeout      = 120 * time.Second
	filesDefaultLimit = 1000
	filesMaxLimit     = 10000
)

type fileEntryResp struct {
	Path    string     `json:"path"`
	Name    string     `json:"name"`
	Size    int64      `json:"size"`
	ModTime *time.Time `json:"modTime"`
	IsDir   bool       `json:"isDir"`
}

type filesResp struct {
	Path       string          `json:"path"`
	Entries    []fileEntryResp `json:"entries"`
	Truncated  bool            `json:"truncated"`
	TotalFiles int64           `json:"totalFiles"`
	TotalDirs  int64           `json:"totalDirs"`
	TotalBytes int64           `json:"totalBytes"`
	NotFound   bool            `json:"notFound,omitempty"`
	Error      string          `json:"error,omitempty"`
}

// listEndpointFiles 列已保存存储位置下的文件与目录（用于核对镜像/备份结果）。
// 目录不存在返回 200 + notFound；连接类失败或超时返回 200 + error（带已统计的部分合计）。
func (s *Server) listEndpointFiles(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit := filesDefaultLimit
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n <= 0 {
			writeErr(w, badf("limit must be a positive integer"))
			return
		}
		limit = min(n, filesMaxLimit)
	}
	recursive := false
	if v := q.Get("recursive"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			writeErr(w, badf("recursive must be true or false"))
			return
		}
		recursive = b
	}
	e, err := s.d.Store.GetEndpoint(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	sub := cleanSub(q.Get("path"))
	ctx, cancel := context.WithTimeout(r.Context(), filesTimeout)
	defer cancel()
	l, err := endpoint.ListFiles(ctx, e, sub, recursive, limit)
	resp := filesResp{Path: sub, Entries: make([]fileEntryResp, 0, len(l.Entries)), Truncated: l.Truncated,
		TotalFiles: l.TotalFiles, TotalDirs: l.TotalDirs, TotalBytes: l.TotalBytes}
	for _, en := range l.Entries {
		resp.Entries = append(resp.Entries, fileEntryResp(en))
	}
	switch {
	case errors.Is(err, endpoint.ErrDirNotFound):
		resp = filesResp{Path: sub, Entries: []fileEntryResp{}, NotFound: true}
	case err != nil:
		resp.Error = err.Error()
	}
	writeJSON(w, 200, resp)
}
