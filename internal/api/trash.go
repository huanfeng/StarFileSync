package api

import (
	"errors"
	"net/http"
	"path/filepath"

	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/mirror"
	"github.com/huanfeng/starfilesync/internal/store"
)

type trashRestoreReq struct {
	EndpointID string `json:"endpointId"` // 镜像目标，须属于该任务
	SubPath    string `json:"subPath"`
	Day        string `json:"day"`  // 2006-01-02
	Path       string `json:"path"` // 相对镜像根的文件或目录；空 = 当天全部
	DestDir    string `json:"destDir"`
	Overwrite  bool   `json:"overwrite"`
}

// restoreTrash 从镜像任务的回收站还原文件：DestDir 为空时还原到任务的源目录，否则还原到运行
// StarFileSync 的机器上的 DestDir。回收站的内容用 GET /api/endpoints/{id}/files 浏览。
//
// 任务运行中拒绝：镜像正在移动文件，此时还原的结果不可预期。
func (s *Server) restoreTrash(w http.ResponseWriter, r *http.Request) {
	t, err := s.d.Store.GetTask(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	var req trashRestoreReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if t.Mode != store.ModeMirror {
		writeErr(w, badf("只有镜像任务有回收站"))
		return
	}
	var target *store.MirrorTarget
	for _, mt := range t.MirrorTargets {
		if mt.EndpointID == req.EndpointID && cleanSub(mt.SubPath) == cleanSub(req.SubPath) {
			target = &mt
		}
	}
	if target == nil {
		writeErr(w, badf("该位置不是这个任务的镜像目标"))
		return
	}
	if req.DestDir != "" && !filepath.IsAbs(req.DestDir) {
		writeErr(w, badf("destDir must be an absolute path"))
		return
	}
	for _, st := range s.d.Runner.Status() {
		if st.TaskID == t.ID && st.Running {
			writeErr(w, &conflict{"任务正在运行，请等它完成后再还原"})
			return
		}
	}

	dst, err := s.d.Store.GetEndpoint(r.Context(), target.EndpointID)
	if err != nil {
		writeErr(w, err)
		return
	}
	to, toSub := endpoint.Endpoint{ID: "restore-" + t.ID, Name: "还原位置", Kind: endpoint.KindLocal, Path: t.SourcePath}, ""
	switch {
	case req.DestDir != "":
		to.Path = filepath.Clean(req.DestDir)
	case t.SourceEndpointID != "":
		if to, err = s.d.Store.GetEndpoint(r.Context(), t.SourceEndpointID); err != nil {
			writeErr(w, err)
			return
		}
		toSub = t.SourcePath
	}
	res, err := mirror.RestoreTrash(r.Context(), dst, target.SubPath, req.Day, cleanSub(req.Path), to, toSub, req.Overwrite)
	if errors.Is(err, mirror.ErrTrashNotFound) {
		writeError(w, http.StatusNotFound, err.Error())
		return
	}
	if err != nil {
		writeErr(w, badf("%v", err))
		return
	}
	writeJSON(w, 200, map[string]any{"files": res.Files, "bytes": res.Bytes, "skipped": res.Skipped,
		"failed": res.Failed, "firstError": res.FirstError})
}
