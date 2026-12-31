package api

import (
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const sampleMountinfo = `22 1 8:1 / / rw,relatime - ext4 /dev/sda1 rw
23 22 0:5 / /proc rw - proc proc rw
24 22 0:6 / /data rw - ext4 /dev/sda2 rw
25 22 8:3 /x /src/sub ro - ext4 /dev/sda3 rw
26 22 8:4 / /backup rw - ext4 /dev/sda4 rw
27 22 8:1 /etc/hosts /etc/hosts rw - ext4 /dev/sda1 rw
28 22 8:5 / /my\040disk rw - ext4 /dev/sda5 rw
`

func TestDockerRoots(t *testing.T) {
	got := dockerRoots(sampleMountinfo)
	want := []string{"/backup", "/data", "/my disk", "/src"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("dockerRoots = %v, want %v", got, want)
	}
}

func TestDockerRoots_ExcludesSystemDirs(t *testing.T) {
	mi := sampleMountinfo + `30 22 0:7 / /usr/local rw - ext4 x rw
31 22 0:8 / /var/lib/x rw - ext4 x rw
32 22 0:9 / /run/secrets rw - tmpfs x rw
33 22 0:10 / /lib64 rw - ext4 x rw
34 22 0:11 / /bin rw - ext4 x rw
35 22 0:12 / /sbin rw - ext4 x rw
`
	want := []string{"/backup", "/data", "/my disk", "/src"}
	if got := dockerRoots(mi); !reflect.DeepEqual(got, want) {
		t.Fatalf("dockerRoots = %v, want %v", got, want)
	}
}

func TestListLocalDirs_DockerSlashIsRoot(t *testing.T) {
	l, err := listLocalDirs("/", true, sampleMountinfo, 100)
	if err != nil || l.Path != "/" || len(l.Entries) != 4 || l.Entries[0].Name != "backup" {
		t.Fatalf("docker '/' = %+v, %v", l, err)
	}
}

func TestListLocalDirs(t *testing.T) {
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "中文 目录"), 0o755)
	os.Mkdir(filepath.Join(root, "b"), 0o755)
	os.WriteFile(filepath.Join(root, "f.txt"), []byte("1"), 0o600)

	l, err := listLocalDirs(root, false, "", 100)
	if err != nil || len(l.Entries) != 2 || l.Entries[0].Name != "b" || l.Entries[1].Name != "中文 目录" || l.Path != root {
		t.Fatalf("list = %+v, %v", l, err)
	}
	if _, err := listLocalDirs("rel/path", false, "", 100); err == nil {
		t.Fatal("相对路径应报错")
	}
	l, err = listLocalDirs(filepath.Join(root, "nope"), false, "", 100)
	if err != nil || !l.NotFound || l.Entries == nil {
		t.Fatalf("notfound = %+v, %v", l, err)
	}
	l, _ = listLocalDirs(root, false, "", 1)
	if !l.Truncated || len(l.Entries) != 1 {
		t.Fatalf("limit = %+v", l)
	}
	// Docker 根：只列挂载白名单
	l, err = listLocalDirs("", true, sampleMountinfo, 100)
	if err != nil || l.Path != "/" || len(l.Entries) != 4 || l.Entries[0].Name != "backup" {
		t.Fatalf("docker roots = %+v, %v", l, err)
	}
}

func TestAPI_FsLocal(t *testing.T) {
	e := newEnv(t)
	e.call("GET", "/api/fs/local?path=/tmp", nil, 401, nil)
	e.setup()
	root := t.TempDir()
	os.Mkdir(filepath.Join(root, "中文 目录"), 0o755)
	os.WriteFile(filepath.Join(root, "f.txt"), []byte("1"), 0o600)
	var l listing
	e.call("GET", "/api/fs/local?path="+urlEscape(root), nil, 200, &l)
	if len(l.Entries) != 1 || l.Entries[0].Name != "中文 目录" {
		t.Fatalf("fs/local = %+v", l)
	}
	e.call("GET", "/api/fs/local?path=rel", nil, 400, nil)
	l = listing{}
	e.call("GET", "/api/fs/local?path="+urlEscape(filepath.Join(root, "no")), nil, 200, &l)
	if !l.NotFound {
		t.Fatalf("notfound = %+v", l)
	}
}

func urlEscape(s string) string { return url.QueryEscape(s) }

type locateResp struct {
	Registered *string `json:"registered"`
	Exists     bool    `json:"exists"`
	Error      string  `json:"error"`
}

func TestAPI_RepoLocate(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, root := e.localEndpoint()
	var r locateResp
	e.call("GET", "/api/repos/locate?endpointId="+ep+"&subPath=kopia", nil, 200, &r)
	if r.Registered != nil || r.Exists || r.Error != "" {
		t.Fatalf("empty = %+v", r)
	}
	// 目录里有 kopia 库标记但未登记
	os.MkdirAll(filepath.Join(root, "other"), 0o755)
	os.WriteFile(filepath.Join(root, "other", "kopia.repository.f"), []byte("x"), 0o600)
	r = locateResp{}
	e.call("GET", "/api/repos/locate?endpointId="+ep+"&subPath=/other/", nil, 200, &r)
	if r.Registered != nil || !r.Exists {
		t.Fatalf("unregistered existing = %+v", r)
	}
	// 登记后命中（subPath 规范化）
	id, code := e.repo(ep, "kopia", "pw-12345")
	if code != 201 {
		t.Fatalf("create repo %d", code)
	}
	r = locateResp{}
	e.call("GET", "/api/repos/locate?endpointId="+ep+"&subPath=/kopia/", nil, 200, &r)
	if r.Registered == nil || *r.Registered != id.ID || !r.Exists {
		t.Fatalf("registered = %+v", r)
	}
	e.call("GET", "/api/repos/locate?endpointId=nope&subPath=", nil, 404, nil)
}

func TestAPI_RepoCreateSameLocation409(t *testing.T) {
	e := newEnv(t)
	e.setup()
	ep, _ := e.localEndpoint()
	if _, code := e.repo(ep, "a", "pw-12345"); code != 201 {
		t.Fatalf("first create = %d", code)
	}
	for _, sub := range []string{"a", "/a/"} {
		code, b, _ := e.do("POST", "/api/repos", map[string]any{
			"name": "dup", "endpointId": ep, "subPath": sub, "password": "pw-12345", "mode": "connect"})
		if code != 409 || !strings.Contains(string(b), "该位置已登记备份库") {
			t.Fatalf("dup %q = %d %s", sub, code, b)
		}
	}
}

func TestDrivesFromMask(t *testing.T) {
	if got := strings.Join(drivesFromMask(1<<2|1<<3|1<<25), ","); got != "C:,D:,Z:" {
		t.Fatalf("drivesFromMask = %s", got)
	}
	if got := drivesFromMask(0); got == nil || len(got) != 0 {
		t.Fatalf("空位图应得到空列表，得到 %v", got)
	}
}
