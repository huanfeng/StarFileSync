//go:build integration

package repomgr

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// kopiaBin 返回官方 kopia CLI 路径：优先 STARFILESYNC_KOPIA_BIN，其次 PATH 中的 kopia，都没有则跳过。
// 可用 `go build -o /tmp/kopia github.com/kopia/kopia`（锁定版本 v0.23.1）构建。
func kopiaBin(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("STARFILESYNC_KOPIA_BIN"); p != "" {
		return p
	}
	p, err := exec.LookPath("kopia")
	if err != nil {
		t.Skip("kopia CLI not found (set STARFILESYNC_KOPIA_BIN or put kopia on PATH)")
	}
	return p
}

func TestKopiaCLICompatible(t *testing.T) {
	bin := kopiaBin(t)
	ctx := context.Background()
	e := newEnv(t, "n")
	if err := e.m.Create(ctx, testRepo("r1", "cli-pw")); err != nil {
		t.Fatalf("Create: %v", err)
	}

	tmp := t.TempDir()
	cfgFile := filepath.Join(tmp, "kopia.config")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append(args, "--config-file", cfgFile)...)
		cmd.Env = append(os.Environ(),
			"KOPIA_CHECK_FOR_UPDATES=false",
			"KOPIA_LOG_DIR="+filepath.Join(tmp, "logs"),
			"KOPIA_CACHE_DIRECTORY="+filepath.Join(tmp, "cache"),
		)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("kopia %v: %v\n%s", args, err, out)
		}
		return string(out)
	}

	run("repo", "connect", "filesystem", "--path", filepath.Join(e.epRoot, "backup", "main"), "--password", "cli-pw")
	out := run("policy", "show", "--global")
	t.Logf("kopia policy show --global:\n%s", out)
	if !strings.Contains(out, "zstd") {
		t.Errorf("global policy does not mention zstd")
	}
	if !strings.Contains(out, "2147483647") {
		t.Errorf("global policy does not keep latest 2147483647 snapshots")
	}
	maint := run("maintenance", "info")
	t.Logf("kopia maintenance info:\n%s", maint)
	if !strings.Contains(maint, "starfilesync@n") {
		t.Errorf("maintenance owner is not starfilesync@n")
	}
}
