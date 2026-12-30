package api

import (
	"context"
	"path"
	"path/filepath"
	"strings"

	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/store"
)

// cleanSub 规范化端点下的子路径：去掉首尾斜杠，消解 . 与 ..（不会越出端点根）。
func cleanSub(sub string) string {
	return strings.Trim(path.Clean("/"+sub), "/")
}

// location 是一个可比较的存储位置：同 key 下 path 互相包含即视为重叠。
// 本机路径（本机源与 local 端点）的 key 为 "local"，path 为绝对路径；
// 其它端点的 key 为 "ep:<ID>"，path 为 "/"+子路径。
type location struct{ key, path string }

func (a location) overlaps(b location) bool {
	if a.key != b.key {
		return false
	}
	within := func(parent, child string) bool {
		return parent == child || parent == "/" || strings.HasPrefix(child, parent+"/")
	}
	return within(a.path, b.path) || within(b.path, a.path)
}

// contains 报告 a 是否等于或包含 b（同一位置，或 b 在 a 之下）。
func (a location) contains(b location) bool {
	if a.key != b.key {
		return false
	}
	return a.path == b.path || a.path == "/" || strings.HasPrefix(b.path, a.path+"/")
}

func localLocation(p string) location { return location{"local", filepath.ToSlash(filepath.Clean(p))} }

// sourceLocations 返回任务各个源的位置；源端点已失效时为空。
func (s *Server) sourceLocations(ctx context.Context, t store.Task) []location {
	if len(t.SourcePaths) > 0 {
		out := make([]location, 0, len(t.SourcePaths))
		for _, p := range t.SourcePaths {
			out = append(out, localLocation(p))
		}
		return out
	}
	if t.SourceEndpointID == "" {
		return []location{localLocation(t.SourcePath)}
	}
	loc, err := s.locate(ctx, t.SourceEndpointID, t.SourcePath)
	if err != nil {
		return nil
	}
	return []location{loc}
}

// checkMirrorVsSources 保证镜像目标不会覆盖其它任务的源（镜像会清空目标里多余的文件）：
//   - 本任务是镜像任务：它的每个目标不能等于或包含任何其它任务（备份或镜像）的源；
//   - 其它镜像任务的目标不能等于或包含本任务的源。
//
// 目标在其它任务的源「里面」（串联用法）仍然允许。
func (s *Server) checkMirrorVsSources(ctx context.Context, t store.Task, srcLocs []location, others []store.Task) error {
	for _, o := range others {
		if o.ID == t.ID {
			continue
		}
		if t.Mode == store.ModeMirror {
			for _, osrc := range s.sourceLocations(ctx, o) {
				for _, mt := range t.MirrorTargets {
					if tl, err := s.locate(ctx, mt.EndpointID, mt.SubPath); err == nil && tl.contains(osrc) {
						return badf("mirror target %s would overwrite the source of task %q", tl.path, o.Name)
					}
				}
			}
		}
		if o.Mode == store.ModeMirror {
			for _, omt := range o.MirrorTargets {
				ol, err := s.locate(ctx, omt.EndpointID, omt.SubPath)
				if err != nil {
					continue
				}
				for _, l := range srcLocs {
					if ol.contains(l) {
						return badf("the source is inside the mirror target of task %q and would be overwritten by it", o.Name)
					}
				}
			}
		}
	}
	return nil
}

func locationOf(ep endpoint.Endpoint, sub string) location {
	sub = cleanSub(sub)
	if ep.Kind == endpoint.KindLocal {
		return location{"local", filepath.ToSlash(filepath.Join(ep.Path, filepath.FromSlash(sub)))}
	}
	return location{"ep:" + ep.ID, "/" + sub}
}

// locate 返回端点 epID 下子路径 sub 的位置；端点不存在时返回 store.ErrNotFound。
func (s *Server) locate(ctx context.Context, epID, sub string) (location, error) {
	ep, err := s.d.Store.GetEndpoint(ctx, epID)
	if err != nil {
		return location{}, err
	}
	return locationOf(ep, sub), nil
}

// mirrorTargetOverlapping 返回镜像目标与 loc 重叠的任务（没有则 ok=false）。
// 目标端点已失效的任务跳过。
func (s *Server) mirrorTargetOverlapping(ctx context.Context, loc location) (store.Task, bool, error) {
	tasks, err := s.d.Store.ListTasks(ctx)
	if err != nil {
		return store.Task{}, false, err
	}
	for _, t := range tasks {
		if t.Mode != store.ModeMirror {
			continue
		}
		for _, mt := range t.MirrorTargets {
			ml, err := s.locate(ctx, mt.EndpointID, mt.SubPath)
			if err == nil && ml.overlaps(loc) {
				return t, true, nil
			}
		}
	}
	return store.Task{}, false, nil
}

// endpointReferenced 报告端点是否被仓库或任务（源端点、镜像目标）引用。
func (s *Server) endpointReferenced(ctx context.Context, id string) (bool, error) {
	repos, err := s.d.Store.ListRepos(ctx)
	if err != nil {
		return false, err
	}
	for _, r := range repos {
		if r.EndpointID == id {
			return true, nil
		}
	}
	tasks, err := s.d.Store.ListTasks(ctx)
	if err != nil {
		return false, err
	}
	for _, t := range tasks {
		if t.SourceEndpointID == id {
			return true, nil
		}
		for _, mt := range t.MirrorTargets {
			if mt.EndpointID == id {
				return true, nil
			}
		}
	}
	return false, nil
}

// locationKeys 是各类端点中决定「指向哪里」的非敏感参数。
var locationKeys = map[endpoint.Kind][]string{
	endpoint.KindWebDAV: {"url"},
	endpoint.KindSMB:    {"host", "share"},
	endpoint.KindS3:     {"endpoint", "bucket"},
	endpoint.KindSFTP:   {"host", "port"},
}

// locationChanged 报告端点修改是否改变了它指向的位置：kind、path，
// 以及 locationKeys 中的参数（webdav 的 url、smb 的 host/share、s3 的 endpoint/bucket、sftp 的 host/port）。
// 凭据和其它参数不算。
func locationChanged(old, cur endpoint.Endpoint) bool {
	if old.Kind != cur.Kind {
		return true
	}
	if cur.Kind == endpoint.KindLocal {
		return filepath.Clean(old.Path) != filepath.Clean(cur.Path)
	}
	for _, k := range locationKeys[cur.Kind] {
		if old.Params[k] != cur.Params[k] {
			return true
		}
	}
	return cleanSub(old.Path) != cleanSub(cur.Path)
}
