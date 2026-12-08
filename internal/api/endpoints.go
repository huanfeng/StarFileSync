package api

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/huanfeng/wind-filesync/internal/endpoint"
)

type endpointDTO struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Kind    string            `json:"kind"`
	Path    string            `json:"path"`
	Params  map[string]string `json:"params"`
	Secrets map[string]string `json:"secrets"` // 响应中的值恒为 "******"（空值为 ""）
}

type endpointReq struct {
	Name    string            `json:"name"`
	Kind    string            `json:"kind"`
	Path    string            `json:"path"`
	Params  map[string]string `json:"params"`
	Secrets map[string]string `json:"secrets"` // 值为 "******" 表示保留原值
}

func toEndpointDTO(e endpoint.Endpoint) endpointDTO {
	red := e.Redacted()
	secrets := make(map[string]string, len(e.Secrets))
	for k := range e.Secrets {
		secrets[k], _ = red[k].(string)
	}
	params := e.Params
	if params == nil {
		params = map[string]string{}
	}
	return endpointDTO{ID: e.ID, Name: e.Name, Kind: string(e.Kind), Path: e.Path, Params: params, Secrets: secrets}
}

func (q endpointReq) endpoint(id string) (endpoint.Endpoint, error) {
	e := endpoint.Endpoint{ID: id, Name: q.Name, Kind: endpoint.Kind(q.Kind), Path: q.Path, Params: q.Params, Secrets: q.Secrets}
	if err := e.Validate(); err != nil {
		return e, badf("%v", err)
	}
	return e, nil
}

func (s *Server) listEndpoints(w http.ResponseWriter, r *http.Request) {
	list, err := s.d.Store.ListEndpoints(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	out := make([]endpointDTO, 0, len(list))
	for _, e := range list {
		out = append(out, toEndpointDTO(e))
	}
	writeJSON(w, 200, out)
}

func (s *Server) getEndpoint(w http.ResponseWriter, r *http.Request) {
	e, err := s.d.Store.GetEndpoint(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, toEndpointDTO(e))
}

func (s *Server) createEndpoint(w http.ResponseWriter, r *http.Request) {
	var req endpointReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	e, err := req.endpoint(uuid.NewString())
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.d.Store.PutEndpoint(r.Context(), e); err != nil {
		writeErr(w, err)
		return
	}
	got, err := s.d.Store.GetEndpoint(r.Context(), e.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Reload()
	writeJSON(w, http.StatusCreated, toEndpointDTO(got))
}

func (s *Server) updateEndpoint(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	old, err := s.d.Store.GetEndpoint(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	var req endpointReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	e, err := req.endpoint(id)
	if err != nil {
		writeErr(w, err)
		return
	}
	// 被引用的端点不能改变指向的位置：已保存任务/仓库的重叠校验是基于原位置做的，
	// 改了位置可能让镜像目标与源或仓库重叠（镜像会删掉仓库文件）。凭据等仍可修改。
	if locationChanged(old, e) {
		used, err := s.endpointReferenced(r.Context(), id)
		if err != nil {
			writeErr(w, err)
			return
		}
		if used {
			writeErr(w, &conflict{"端点已被仓库或任务使用，不能修改类型或位置（路径、地址、主机）；只能修改名称、凭据等其它参数"})
			return
		}
	}
	if err := s.d.Store.PutEndpoint(r.Context(), e); err != nil {
		writeErr(w, err)
		return
	}
	got, err := s.d.Store.GetEndpoint(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.clearRetentionFailures()
	s.d.Runner.Reload()
	writeJSON(w, 200, toEndpointDTO(got))
}

func (s *Server) deleteEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteEndpoint(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	s.clearRetentionFailures()
	s.d.Runner.Reload()
	w.WriteHeader(http.StatusNoContent)
}

// probeEndpoint 总是返回 200：{ok, error, note?}，连通性失败不是 API 错误。
func (s *Server) probeEndpoint(w http.ResponseWriter, r *http.Request) {
	e, err := s.d.Store.GetEndpoint(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	note, err := endpoint.Probe(r.Context(), e)
	if err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	resp := map[string]any{"ok": true, "error": ""}
	if note != "" {
		resp["note"] = note // 如「目录尚不存在，首次使用时会自动创建」
	}
	writeJSON(w, 200, resp)
}
