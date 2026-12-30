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
