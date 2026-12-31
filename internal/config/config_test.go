package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func noEnv(string) string { return "" }

func dockerEnv(k string) string {
	if k == "STARFILESYNC_IN_DOCKER" {
		return "1"
	}
	return ""
}

func TestLoad_Defaults(t *testing.T) {
	c, err := Load(nil, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:8730" {
		t.Errorf("Listen = %q", c.Listen)
	}
	if !strings.HasSuffix(c.DataDir, "starfilesync") {
		t.Errorf("DataDir = %q", c.DataDir)
	}
	if c.NodeName == "" {
		t.Error("NodeName empty")
	}
}

func TestLoad_Docker(t *testing.T) {
	c, err := Load(nil, dockerEnv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "0.0.0.0:8730" {
		t.Errorf("Listen = %q", c.Listen)
	}
	if c.DataDir != "/data" {
		t.Errorf("DataDir = %q", c.DataDir)
	}
}

func TestLoad_FlagsOverride(t *testing.T) {
	c, err := Load([]string{"--listen", ":9000", "--data-dir", "/x", "--node-name", "n1"}, dockerEnv)
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":9000" || c.DataDir != "/x" || c.NodeName != "n1" {
		t.Errorf("got %+v", c)
	}
}

func TestEnsureDataDir_Perm(t *testing.T) {
	c := Config{DataDir: filepath.Join(t.TempDir(), "d")}
	if err := c.EnsureDataDir(); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(c.DataDir)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o700 {
		t.Errorf("mode = %v", fi.Mode().Perm())
	}
}

func TestPaths(t *testing.T) {
	c := Config{DataDir: "/d"}
	if c.DBPath() != filepath.Join("/d", "starfilesync.db") || c.RepoConfigDir() != filepath.Join("/d", "repos") {
		t.Errorf("%s %s", c.DBPath(), c.RepoConfigDir())
	}
}

func TestLoad_Env(t *testing.T) {
	env := map[string]string{"STARFILESYNC_DATA_DIR": "/var/lib/x", "STARFILESYNC_LISTEN": "0.0.0.0:1", "STARFILESYNC_NODE_NAME": "n"}
	get := func(k string) string { return env[k] }
	c, err := Load(nil, get)
	if err != nil || c.DataDir != "/var/lib/x" || c.Listen != "0.0.0.0:1" || c.NodeName != "n" {
		t.Fatalf("环境变量未生效：%+v %v", c, err)
	}
	if c, _ = Load([]string{"--listen", ":9"}, get); c.Listen != ":9" {
		t.Fatalf("命令行应优先于环境变量：%+v", c)
	}
}

func TestInitialPassword(t *testing.T) {
	f := filepath.Join(t.TempDir(), "pw")
	if err := os.WriteFile(f, []byte("from-file \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		env  map[string]string
		want string
	}{
		{nil, ""},
		{map[string]string{"STARFILESYNC_ADMIN_PASSWORD_FILE": f}, "from-file "},
		{map[string]string{"STARFILESYNC_ADMIN_PASSWORD_FILE": f, "STARFILESYNC_ADMIN_PASSWORD": "direct"}, "direct"},
		{map[string]string{"STARFILESYNC_ADMIN_PASSWORD_FILE": f + ".missing"}, ""},
	} {
		got, err := InitialPassword(func(k string) string { return c.env[k] })
		if err != nil || got != c.want {
			t.Errorf("%v → %q, %v；应为 %q", c.env, got, err, c.want)
		}
	}
}
