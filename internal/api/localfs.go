package api

import (
	"bufio"
	"context"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/huanfeng/starfilesync/internal/endpoint"
	"github.com/huanfeng/starfilesync/internal/store"
)

const mountInfoPath = "/proc/self/mountinfo"

// dockerHiddenTop 是 Docker 里不当作数据目录的第一层系统目录（lib* 另按前缀判断）。
var dockerHiddenTop = map[string]bool{"proc": true, "sys": true, "dev": true, "etc": true,
	"usr": true, "bin": true, "sbin": true, "run": true, "var": true}

func isDockerHidden(top string) bool {
	return dockerHiddenTop[top] || strings.HasPrefix(top, "lib")
}

// dockerRoots 解析 mountinfo 文本，返回挂载点的第一层目录（如 /src、/backup、/data），
// 去重排序；排除 /、/proc、/sys、/dev、/etc、/usr、/bin、/sbin、/lib*、/run、/var 这类系统挂载。
func dockerRoots(mountinfo string) []string {
	set := map[string]bool{}
	sc := bufio.NewScanner(strings.NewReader(mountinfo))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 5 {
			continue
		}
		mp := unescapeMount(f[4])
		if !strings.HasPrefix(mp, "/") {
			continue
		}
		top, _, _ := strings.Cut(strings.TrimPrefix(mp, "/"), "/")
		if top == "" || isDockerHidden(top) {
			continue
		}
		set["/"+top] = true
	}
	out := make([]string, 0, len(set))
	for k := range set {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// unescapeMount 还原 mountinfo 中的八进制转义（如 \040 表示空格）。
func unescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) {
			if n, err := strconv.ParseUint(s[i+1:i+4], 8, 8); err == nil {
				b.WriteByte(byte(n))
				i += 3
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// listLocalDirs 列服务器本机目录 path 的子目录（只含目录，跟随符号链接，按名称排序）。
// path 为空（Docker 下 "/" 等同于空）时列根：Docker 下为 dockerRoots(mountinfo)，否则为 "/" 的子目录
// （Windows 列盘符，"/" 与空路径相同）。
// path 非空必须是绝对路径，否则返回错误（调用方按 400 处理）。
// 目录不存在 → NotFound；读取失败 → Error（均不作为 error 返回）。
func listLocalDirs(path string, inDocker bool, mountinfo string, limit int) (dirListing, error) {
	if runtime.GOOS == "windows" && (path == "" || path == "/" || path == `\`) {
		names, err := listDrives()
		l := capListing("/", names, limit)
		if err != nil {
			l.Error = "读取盘符失败：" + err.Error()
		}
		return l, nil
	}
	if path == "" || (inDocker && filepath.Clean(path) == "/") {
		if inDocker {
			names := make([]string, 0)
			for _, r := range dockerRoots(mountinfo) {
				names = append(names, strings.TrimPrefix(r, "/"))
			}
			return capListing("/", names, limit), nil
		}
		path = "/"
	}
	if !filepath.IsAbs(path) {
		return dirListing{}, badf("本机路径必须是绝对路径")
	}
	des, err := os.ReadDir(path)
	if err != nil {
		l := newListing(path, nil, false)
		if errors.Is(err, fs.ErrNotExist) {
			l.NotFound = true
		} else {
			l.Error = err.Error()
		}
		return l, nil
	}
	names := make([]string, 0, len(des))
	for _, d := range des {
		isDir := d.IsDir()
		if !isDir && d.Type()&fs.ModeSymlink != 0 {
			if st, err := os.Stat(filepath.Join(path, d.Name())); err == nil && st.IsDir() {
				isDir = true
			}
		}
		if isDir {
			names = append(names, d.Name())
		}
	}
	sort.Strings(names)
	return capListing(path, names, limit), nil
}

// drivesFromMask 把盘符位图（最低位为 A:）转成盘符列表。
func drivesFromMask(mask uint32) []string {
	out := []string{}
	for i := 0; i < 26; i++ {
		if mask&(1<<i) != 0 {
			out = append(out, string(rune('A'+i))+":")
		}
	}
	return out
}

func capListing(path string, names []string, limit int) dirListing {
	truncated := false
	if limit > 0 && len(names) > limit {
		names, truncated = names[:limit], true
	}
	return newListing(path, names, truncated)
}

func inDocker() bool { return os.Getenv("STARFILESYNC_IN_DOCKER") == "1" }

func readMountinfo() (string, error) {
	b, err := os.ReadFile(mountInfoPath)
	return string(b), err
}

// listLocal 读取运行环境后调用 listLocalDirs；Docker 下读不到 mountinfo 时在响应里带 error。
func listLocal(path string, limit int) (dirListing, error) {
	docker := inDocker()
	mi, miErr := "", error(nil)
	if docker {
		mi, miErr = readMountinfo()
	}
	l, err := listLocalDirs(path, docker, mi, limit)
	if err == nil && miErr != nil && len(l.Entries) == 0 && l.Error == "" {
		l.Error = "读取挂载信息失败：" + miErr.Error()
	}
	return l, err
}

// fsLocal 处理 GET /api/fs/local?path=：列服务器本机目录。
func (s *Server) fsLocal(w http.ResponseWriter, r *http.Request) {
	l, err := listLocal(r.URL.Query().Get("path"), browseLimit)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, l)
}

const repoMarker = "kopia.repository.f"

// locateRepo 处理 GET /api/repos/locate：判断某位置的备份库状态。
// 已登记（取最早的一个）时不访问远端；否则检测是否存在 kopia.repository.f（5 秒超时，失败视为未知）。
func (s *Server) locateRepo(w http.ResponseWriter, r *http.Request) {
	epID, sub := r.URL.Query().Get("endpointId"), cleanSub(r.URL.Query().Get("subPath"))
	ep, err := s.d.Store.GetEndpoint(r.Context(), epID)
	if err != nil {
		writeErr(w, err)
		return
	}
	existing, err := s.repoAt(r.Context(), epID, sub)
	if err != nil {
		writeErr(w, err)
		return
	}
	if existing != nil {
		writeJSON(w, 200, map[string]any{"registered": existing.ID, "exists": true})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Second)
	defer cancel()
	ok, err := endpoint.FileExists(ctx, ep, sub, repoMarker)
	if err != nil {
		writeJSON(w, 200, map[string]any{"registered": nil, "exists": false, "error": err.Error()})
		return
	}
	writeJSON(w, 200, map[string]any{"registered": nil, "exists": ok})
}

// repoAt 返回已登记在 endpointId + 规范化 subPath 的最早一个仓库，没有则为 nil。
func (s *Server) repoAt(ctx context.Context, endpointID, sub string) (*store.Repo, error) {
	list, err := s.d.Store.ListRepos(ctx)
	if err != nil {
		return nil, err
	}
	var best *store.Repo
	for i := range list {
		x := list[i]
		if x.EndpointID != endpointID || cleanSub(x.SubPath) != sub {
			continue
		}
		if best == nil || x.CreatedAt.Before(best.CreatedAt) {
			best = &x
		}
	}
	return best, nil
}
