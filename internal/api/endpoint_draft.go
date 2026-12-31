package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	"github.com/huanfeng/starfilesync/internal/endpoint"
)

const (
	browseTimeout = 10 * time.Second
	browseLimit   = 1000
)

// draftReq 是未保存（或编辑中）的存储位置配置；带 ID 时可沿用该端点已存的秘密。
type draftReq struct {
	endpointReq
	ID string `json:"id"`
}

// errLocationChangedSecret 是改了连接位置却仍沿用旧秘密时的错误。
func errLocationChangedSecret() error { return badf("更改了连接位置，请重新填写密码") }

func hasMaskedSecret(secrets map[string]string) bool {
	for _, v := range secrets {
		if v == endpoint.Mask {
			return true
		}
	}
	return false
}

// resolveSecrets 把草稿转成端点（不做 Validate），并按规则处理秘密占位符：
// 无 id 原样使用；有 id 读旧端点，位置变了而秘密仍是 "******" → 400，
// 否则把 "******" 替换为旧值。旧端点不存在返回 store.ErrNotFound。
// ignorePath 为 true 时判断「是否改了位置」不比较 path（浏览本就不使用草稿的 path）。
func (s *Server) resolveSecrets(ctx context.Context, req draftReq, ignorePath bool) (endpoint.Endpoint, error) {
	e := endpoint.Endpoint{ID: req.ID, Name: req.Name, Kind: endpoint.Kind(req.Kind), Path: req.Path, Params: req.Params}
	e.Secrets = make(map[string]string, len(req.Secrets))
	for k, v := range req.Secrets {
		e.Secrets[k] = v
	}
	if req.ID == "" {
		return e, nil
	}
	old, err := s.d.Store.GetEndpoint(ctx, req.ID)
	if err != nil {
		return e, err
	}
	cmp := e
	if ignorePath {
		cmp.Path = old.Path
	}
	if err := reuseSecrets(old, &cmp); err != nil {
		return e, err
	}
	e.Secrets = cmp.Secrets
	return e, nil
}

// reuseSecrets 对 cur 中值为 "******" 的秘密沿用 old 的值；位置改变时拒绝（避免把旧凭据发往新地址）。
func reuseSecrets(old endpoint.Endpoint, cur *endpoint.Endpoint) error {
	if !hasMaskedSecret(cur.Secrets) {
		return nil
	}
	if locationChanged(old, *cur) {
		return errLocationChangedSecret()
	}
	for k, v := range cur.Secrets {
		if v != endpoint.Mask {
			continue
		}
		if ov, ok := old.Secrets[k]; ok {
			cur.Secrets[k] = ov
		} else {
			delete(cur.Secrets, k)
		}
	}
	return nil
}

// resolveDraft 解析并校验草稿配置，得到可直接连接的端点。
func (s *Server) resolveDraft(ctx context.Context, req draftReq) (endpoint.Endpoint, error) {
	e, err := s.resolveSecrets(ctx, req, false)
	if err != nil {
		return e, err
	}
	if e.Name == "" {
		e.Name = "draft"
	}
	if err := e.Validate(); err != nil {
		return e, badf("%v", err)
	}
	return e, nil
}

// testEndpoint 测试未保存的配置；与 probeEndpoint 一样，连通性失败也返回 200。
func (s *Server) testEndpoint(w http.ResponseWriter, r *http.Request) {
	var req draftReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	e, err := s.resolveDraft(r.Context(), req)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeProbe(w, r.Context(), e)
}

func writeProbe(w http.ResponseWriter, ctx context.Context, e endpoint.Endpoint) {
	note, err := endpoint.Probe(ctx, e)
	if err != nil {
		resp := map[string]any{"ok": false, "error": err.Error()}
		// SFTP 尚未确认主机密钥，或服务器的密钥与已确认的不符：带上当前密钥与指纹，由用户核对后确认。
		if e.Kind == endpoint.KindSFTP {
			if hk, kerr := endpoint.FetchHostKey(ctx, e); kerr == nil && !hk.MatchedBy(e.Params["host_keys"]) {
				resp["hostKey"] = map[string]any{"key": hk.Key, "fingerprint": hk.Fingerprint,
					"changed": strings.TrimSpace(e.Params["host_keys"]) != ""}
			}
		}
		writeJSON(w, 200, resp)
		return
	}
	resp := map[string]any{"ok": true, "error": ""}
	if note != "" {
		resp["note"] = note
	}
	writeJSON(w, 200, resp)
}

type dirEntry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

// dirListing 是目录浏览的统一响应（也供本机目录接口复用）。
type dirListing struct {
	Path      string     `json:"path"`
	Entries   []dirEntry `json:"entries"`
	Truncated bool       `json:"truncated,omitempty"`
	NotFound  bool       `json:"notFound,omitempty"`
	Error     string     `json:"error,omitempty"`
}

// newListing 由目录名构造响应；entries 恒为非 nil。
func newListing(path string, names []string, truncated bool) dirListing {
	l := dirListing{Path: path, Entries: make([]dirEntry, 0, len(names)), Truncated: truncated}
	for _, n := range names {
		l.Entries = append(l.Entries, dirEntry{Name: n, Dir: true})
	}
	return l
}

type browseReq struct {
	Endpoint   *draftReq `json:"endpoint"`
	EndpointID string    `json:"endpointId"`
	Path       string    `json:"path"`
}

// browseEndpoint 列存储位置下的子目录。已保存端点的 path 相对 e.Path；
// 草稿以「无 Path」打开（SMB 根=共享列表、S3 根=桶列表、WebDAV 根=url），path 相对后端根。
// 目录不存在返回 200 + notFound；连接类失败返回 200 + error。
func (s *Server) browseEndpoint(w http.ResponseWriter, r *http.Request) {
	var req browseReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if (req.Endpoint == nil) == (req.EndpointID == "") {
		writeErr(w, badf("须且只能提供 endpoint 或 endpointId 之一"))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), browseTimeout)
	defer cancel()

	var (
		e     endpoint.Endpoint
		sub   string // 相对 e.Path 的子路径（远端），或本机绝对路径
		shown string
		err   error
	)
	if req.EndpointID != "" {
		if e, err = s.d.Store.GetEndpoint(ctx, req.EndpointID); err != nil {
			writeErr(w, err)
			return
		}
		sub = cleanSub(req.Path)
		shown = sub
		if e.Kind == endpoint.KindLocal {
			sub = filepath.Join(e.Path, filepath.FromSlash(sub))
		}
	} else {
		if e, err = s.resolveSecrets(ctx, *req.Endpoint, true); err != nil {
			writeErr(w, err)
			return
		}
		if e.Name == "" {
			e.Name = "draft"
		}
		if e.Kind == endpoint.KindLocal {
			sub, shown = req.Path, req.Path // 空路径 = 本机根（Docker 下为挂载白名单）
		} else {
			// S3 根是桶列表，没有 Path 过不了 Validate，只校验其它类型
			if err := e.Validate(); err != nil && e.Kind != endpoint.KindS3 {
				writeErr(w, badf("%v", err))
				return
			}
			e.Path = ""
			sub = cleanSub(req.Path)
			shown = sub
		}
	}

	if e.Kind == endpoint.KindLocal {
		l, err := listLocal(sub, browseLimit)
		if err != nil {
			writeErr(w, err)
			return
		}
		if req.EndpointID != "" {
			l.Path = shown // 已保存端点按相对 e.Path 的子路径展示
		}
		writeJSON(w, 200, l)
		return
	}
	names, truncated, err := endpoint.ListDirs(ctx, e, sub, browseLimit)
	l := newListing(shown, names, truncated)
	switch {
	case errors.Is(err, endpoint.ErrDirNotFound):
		l.NotFound = true
	case err != nil:
		l.Error = err.Error()
	}
	writeJSON(w, 200, l)
}
