package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/runner"
	"github.com/huanfeng/starfilesync/internal/store"
)

type repoDTO struct {
	ID         string    `json:"id"`
	Name       string    `json:"name"`
	EndpointID string    `json:"endpointId"`
	SubPath    string    `json:"subPath"`
	Maintainer bool      `json:"maintainer"`
	CreatedAt  time.Time `json:"createdAt"`
	// RetentionWarning 为 true 表示仓库全局保留策略不是永久保留（starfilesync 任务仍按任务设置保留）。
	RetentionWarning bool `json:"retentionWarning"`
	// LastVerify 是最近一次完整性校验的结果，从未校验过为 null；Busy 表示正在维护或校验。
	LastVerify *runner.VerifyRecord `json:"lastVerify"`
	Busy       bool                 `json:"busy"`
}

func (s *Server) toRepoDTO(ctx context.Context, r store.Repo) repoDTO {
	return repoDTO{ID: r.ID, Name: r.Name, EndpointID: r.EndpointID, SubPath: r.SubPath, Maintainer: r.Maintainer, CreatedAt: r.CreatedAt,
		RetentionWarning: s.retentionWarning(ctx, r.ID), LastVerify: s.d.Runner.LastVerify(ctx, r.ID), Busy: s.d.Runner.Verifying(r.ID)}
}

const (
	retentionCheckTimeout = 3 * time.Second // 单个仓库检查最长等待
	retentionFailTTL      = 5 * time.Minute // 检查失败（含超时）后不再重试的时间
)

// retentionEntry 是 globalForever 缓存的值：成功结果长期有效；失败结果只缓存到 failUntil；
// checking 表示已有一次检查在途（同一仓库同时只允许一个）。
type retentionEntry struct {
	forever   bool
	failed    bool
	checking  bool
	failUntil time.Time
}

// clearRetentionFailures 丢弃失败缓存与（可能已超时的）在途标记之外的失败条目。
// 端点或仓库变化后调用，让下一次列出时重新检查。成功结果与仓库内容有关而非端点，保留。
func (s *Server) clearRetentionFailures() {
	s.globalForever.Range(func(k, v any) bool {
		if v.(retentionEntry).failed {
			s.globalForever.Delete(k)
		}
		return true
	})
}

// retentionWarning 报告仓库全局保留策略是否不是永久保留。结果按仓库缓存（进程内），
// 避免每次列出仓库都打开所有仓库。远端不可达时每次检查最多等 3 秒，
// 失败按「不告警」缓存 5 分钟；同一仓库同时只有一个检查在途，其余请求按不告警返回。
// 用 kopia CLI 改了全局策略后，重启 starfilesync 或重新连接仓库即可刷新。
func (s *Server) retentionWarning(ctx context.Context, repoID string) bool {
	checking := retentionEntry{checking: true}
	v, loaded := s.globalForever.LoadOrStore(repoID, checking)
	if loaded {
		e := v.(retentionEntry)
		switch {
		case e.checking:
			return false
		case !e.failed:
			return !e.forever
		case time.Now().Before(e.failUntil):
			return false
		}
		// 失败缓存已过期：抢占检查权，抢不到说明别人已经在查。
		if !s.globalForever.CompareAndSwap(repoID, v, checking) {
			return false
		}
	}
	cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), retentionCheckTimeout)
	type result struct {
		forever bool
		err     error
	}
	ch := make(chan result, 1)
	go func() {
		defer cancel()
		f, err := s.d.Repos.GlobalRetentionIsForever(cctx, repoID)
		ch <- result{f, err}
		if err == nil { // 即使调用方已超时放弃，迟到的成功结果仍可写入缓存
			if cur, ok := s.globalForever.Load(repoID); ok && cur.(retentionEntry).failed {
				s.globalForever.CompareAndSwap(repoID, cur, retentionEntry{forever: f})
			}
		}
	}()
	fail := func(err error) bool {
		slog.Warn("api: check global retention", "repo", repoID, "err", err)
		s.globalForever.Store(repoID, retentionEntry{failed: true, failUntil: time.Now().Add(retentionFailTTL)})
		return false
	}
	select {
	case res := <-ch:
		if res.err != nil {
			return fail(res.err)
		}
		s.globalForever.Store(repoID, retentionEntry{forever: res.forever})
		return !res.forever
	case <-time.After(retentionCheckTimeout):
		return fail(context.DeadlineExceeded)
	}
}

type repoReq struct {
	Name       string `json:"name"`
	EndpointID string `json:"endpointId"`
	SubPath    string `json:"subPath"`
	Password   string `json:"password"`
	Mode       string `json:"mode"`
}

func (s *Server) listRepos(w http.ResponseWriter, r *http.Request) {
	list, err := s.d.Store.ListRepos(r.Context())
	if err != nil {
		writeErr(w, err)
		return
	}
	// 并行检查，最多 4 个并发；不可达仓库各自最多等 3 秒并缓存失败。
	out := make([]repoDTO, len(list))
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	for i, x := range list {
		wg.Add(1)
		sem <- struct{}{}
		go func() {
			defer func() { <-sem; wg.Done() }()
			out[i] = s.toRepoDTO(r.Context(), x)
		}()
	}
	wg.Wait()
	writeJSON(w, 200, out)
}

func (s *Server) createRepo(w http.ResponseWriter, r *http.Request) {
	var req repoReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeErr(w, badf("name is required"))
		return
	}
	if req.Password == "" {
		writeErr(w, badf("password is required"))
		return
	}
	if req.Mode != "create" && req.Mode != "connect" {
		writeErr(w, badf("mode must be \"create\" or \"connect\""))
		return
	}
	ep, err := s.d.Store.GetEndpoint(r.Context(), req.EndpointID)
	if err != nil {
		writeErr(w, badf("endpoint %q does not exist", req.EndpointID))
		return
	}
	// 同一位置（端点 + 规范化子路径）只登记一个备份库。
	if dup, err := s.repoAt(r.Context(), req.EndpointID, cleanSub(req.SubPath)); err != nil {
		writeErr(w, err)
		return
	} else if dup != nil {
		writeErr(w, &conflict{msg: "该位置已登记备份库"})
		return
	}
	// 仓库不能落在镜像目标里（或包含镜像目标）：镜像运行会删除目标端多出的文件。
	if t, ok, err := s.mirrorTargetOverlapping(r.Context(), locationOf(ep, req.SubPath)); err != nil {
		writeErr(w, err)
		return
	} else if ok {
		writeErr(w, badf("仓库位置与镜像任务「%s」的镜像目标重叠，镜像运行会删除仓库文件", t.Name))
		return
	}
	repo := store.Repo{ID: uuid.NewString(), Name: req.Name, EndpointID: req.EndpointID, SubPath: req.SubPath, Password: req.Password}
	if req.Mode == "create" {
		err = s.d.Repos.Create(r.Context(), repo)
	} else {
		err = s.d.Repos.Connect(r.Context(), repo)
	}
	if err != nil {
		// 已有仓库(409)等已识别的错误走统一映射；其余（密码错误、端点不可达等）按 400 返回原因。
		if mapped := classify(err); mapped != nil {
			writeErr(w, mapped)
			return
		}
		writeErr(w, badf("%v", err))
		return
	}
	got, err := s.d.Store.GetRepo(r.Context(), repo.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	s.d.Runner.Reload()
	writeJSON(w, http.StatusCreated, s.toRepoDTO(r.Context(), got))
}

// deleteRepo 只断开连接（本机记录与配置），绝不删除远端数据。
func (s *Server) deleteRepo(w http.ResponseWriter, r *http.Request) {
	if _, ok := s.repo(w, r); !ok {
		return
	}
	if err := s.d.Repos.Disconnect(r.Context(), r.PathValue("id")); err != nil {
		writeErr(w, err)
		return
	}
	s.globalForever.Delete(r.PathValue("id"))
	s.d.Runner.Reload()
	w.WriteHeader(http.StatusNoContent)
}

// verifyRepo 立即在后台校验仓库，结果见仓库列表的 lastVerify；已在维护或校验时返回 409。
func (s *Server) verifyRepo(w http.ResponseWriter, r *http.Request) {
	rp, ok := s.repo(w, r)
	if !ok {
		return
	}
	if err := s.d.Runner.VerifyRepo(rp.ID); errors.Is(err, runner.ErrVerifyRunning) {
		writeErr(w, &conflict{"该备份库正在维护或校验"})
		return
	} else if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, map[string]bool{"ok": true})
}

// repo 取路径中的仓库，不存在时写 404。
func (s *Server) repo(w http.ResponseWriter, r *http.Request) (store.Repo, bool) {
	rp, err := s.d.Store.GetRepo(r.Context(), r.PathValue("id"))
	if err != nil {
		writeErr(w, err)
		return rp, false
	}
	return rp, true
}

// recovery 输出「导出恢复信息」：端点类型、非敏感参数与官方 kopia CLI 连接命令。
// 命令中的密码与凭据一律用占位符，不含任何真实秘密。
func (s *Server) recovery(w http.ResponseWriter, r *http.Request) {
	rp, ok := s.repo(w, r)
	if !ok {
		return
	}
	e, err := s.d.Store.GetEndpoint(r.Context(), rp.EndpointID)
	if err != nil {
		writeErr(w, err)
		return
	}
	text, err := recoveryText(rp, e)
	if err != nil {
		writeErr(w, badf("%v", err))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", `attachment; filename="recovery.txt"`)
	fmt.Fprint(w, text)
}

func recoveryText(rp store.Repo, e endpoint.Endpoint) (string, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "仓库: %s\n端点: %s (%s)\n", rp.Name, e.Name, e.Kind)
	if rp.SubPath != "" {
		fmt.Fprintf(&b, "子路径: %s\n", rp.SubPath)
	}
	fmt.Fprintf(&b, "路径: %s\n", e.Path)
	for _, k := range sortedKeys(e.Params) {
		v := e.Params[k]
		if k == "url" || k == "endpoint" || k == "host" { // 仅地址类参数可能内嵌凭据；user 等不处理
			v = stripUserinfo(v)
		}
		fmt.Fprintf(&b, "参数 %s: %s\n", k, v)
	}
	b.WriteString("\n仓库密码、访问密钥等敏感信息不在此导出，请从你的密码管理处取回，替换下面命令中的 <…> 占位符。\n")
	b.WriteString("使用官方 kopia 命令行即可直接打开此仓库:\n\n")

	switch e.Kind {
	case endpoint.KindLocal:
		fmt.Fprintf(&b, "kopia repo connect filesystem --path %s --password <PASSWORD>\n", filepath.Join(e.Path, rp.SubPath))
	case endpoint.KindS3:
		full := strings.Trim(path.Join(e.Path, rp.SubPath), "/")
		bucket, prefix, _ := strings.Cut(full, "/")
		if prefix != "" {
			prefix += "/"
		}
		host, noTLS, err := s3Host(e.Params["endpoint"])
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "kopia repo connect s3 --bucket %s", bucket)
		if prefix != "" {
			fmt.Fprintf(&b, " --prefix %s", prefix)
		}
		fmt.Fprintf(&b, " --endpoint %s", host)
		if noTLS {
			b.WriteString(" --disable-tls")
		}
		if reg := e.Params["region"]; reg != "" {
			fmt.Fprintf(&b, " --region %s", reg)
		}
		b.WriteString(" --access-key <ACCESS_KEY> --secret-access-key <SECRET_KEY> --password <PASSWORD>\n")
	case endpoint.KindWebDAV:
		u, err := url.Parse(e.Params["url"])
		if err != nil {
			return "", fmt.Errorf("invalid webdav url: %w", err)
		}
		u.User = nil // 去掉 URL 中内嵌的用户名/密码
		base := strings.TrimRight(u.String(), "/")
		full := strings.Trim(path.Join(e.Path, rp.SubPath), "/")
		if full != "" {
			base += "/" + full
		}
		fmt.Fprintf(&b, "kopia repo connect webdav --url %s --webdav-username %s --webdav-password <WEBDAV_PASSWORD> --password <PASSWORD>\n",
			base, e.Params["user"])
	case endpoint.KindSMB:
		share, dir, _ := strings.Cut(strings.Trim(e.Path, "/"), "/")
		fmt.Fprintf(&b, "此仓库位于 SMB 共享 //%s/%s（用户 %s）。先把它挂载到本机，例如:\n", e.Params["host"], share, e.Params["user"])
		b.WriteString("  mount -t cifs //" + e.Params["host"] + "/" + share + " /mnt/starfilesync -o username=" + e.Params["user"] + "\n")
		b.WriteString("然后对挂载后的路径执行:\n\n")
		fmt.Fprintf(&b, "kopia repo connect filesystem --path %s --password <PASSWORD>\n",
			path.Join("/mnt/starfilesync", dir, rp.SubPath))
	case endpoint.KindSFTP:
		port := e.Params["port"]
		if port == "" {
			port = "22"
		}
		auth := "--sftp-password <SFTP_PASSWORD>"
		if kf := e.Params["key_file"]; kf != "" {
			auth = "--keyfile " + kf
		}
		fmt.Fprintf(&b, "kopia repo connect sftp --host %s --port %s --username %s --path %s %s --known-hosts <KNOWN_HOSTS 文件> --password <PASSWORD>\n",
			e.Params["host"], port, e.Params["user"], path.Join("/", e.Path, rp.SubPath), auth)
	default:
		return "", fmt.Errorf("unsupported endpoint kind %q", e.Kind)
	}
	return b.String(), nil
}

// s3Host 解析 s3 端点的 endpoint 参数，返回主机（含端口）及是否为明文 http。
// 逻辑与 internal/blobstore 的同名未导出函数保持一致（该包不导出，且调用 kopia 的代码不宜扩散到此处）。
func s3Host(raw string) (host string, noTLS bool, err error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "s3.amazonaws.com", false, nil
	}
	if !strings.Contains(raw, "://") {
		h, _, _ := strings.Cut(raw, "/")
		if i := strings.LastIndex(h, "@"); i >= 0 { // 去掉内嵌凭据
			h = h[i+1:]
		}
		return h, false, nil
	}
	u, err := url.Parse(raw)
	if err != nil {
		return "", false, fmt.Errorf("invalid s3 endpoint %q: %w", raw, err)
	}
	switch strings.ToLower(u.Scheme) {
	case "http":
		noTLS = true
	case "https":
	default:
		return "", false, fmt.Errorf("invalid s3 endpoint %q: unsupported scheme %q", raw, u.Scheme)
	}
	u.User = nil
	if u.Host == "" {
		return "", false, fmt.Errorf("invalid s3 endpoint %q: missing host", raw)
	}
	return u.Host, noTLS, nil
}

// sortedKeys 返回可安全展示的参数名（排序；名字像凭据的参数不展示）。
func sortedKeys(m map[string]string) []string {
	var keys []string
	for k := range m {
		l := strings.ToLower(k)
		if strings.Contains(l, "key") || strings.Contains(l, "pass") || strings.Contains(l, "secret") || strings.Contains(l, "token") {
			continue
		}
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// stripUserinfo 去掉参数值中可能内嵌的 user:pass@ 凭据。
func stripUserinfo(v string) string {
	if strings.Contains(v, "://") {
		if u, err := url.Parse(v); err == nil {
			u.User = nil
			return u.String()
		}
		return "<invalid>"
	}
	head, rest, hasPath := strings.Cut(v, "/")
	if i := strings.LastIndex(head, "@"); i >= 0 {
		head = head[i+1:]
	}
	if hasPath {
		return head + "/" + rest
	}
	return head
}
