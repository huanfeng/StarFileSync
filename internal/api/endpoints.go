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
	if _, err := s.d.Store.GetEndpoint(r.Context(), id); err != nil {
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
	if err := s.d.Store.PutEndpoint(r.Context(), e); err != nil {
		writeErr(w, err)
		return
	}
	got, err := s.d.Store.GetEndpoint(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Reload()
	writeJSON(w, 200, toEndpointDTO(got))
}

func (s *Server) deleteEndpoint(w http.ResponseWriter, r *http.Request) {
	if err := s.d.Store.DeleteEndpoint(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Reload()
	w.WriteHeader(http.StatusNoContent)
}

// probeEndpoint 总是返回 200：{ok, error}，连通性失败不是 API 错误。
func (s *Server) probeEndpoint(w http.ResponseWriter, r *http.Request) {
	e, err := s.d.Store.GetEndpoint(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := endpoint.Probe(r.Context(), e); err != nil {
		writeJSON(w, 200, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "error": ""})
}
