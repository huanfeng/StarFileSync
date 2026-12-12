package config

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

func TestEnsureLocalToken(t *testing.T) {
	dir := t.TempDir()
	tok, err := EnsureLocalToken(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(tok) {
		t.Fatalf("token = %q, want 64 hex", tok)
	}
	fi, err := os.Stat(filepath.Join(dir, "local-token"))
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("perm = %v, want 0600", fi.Mode().Perm())
	}
	again, err := EnsureLocalToken(dir)
	if err != nil || again != tok {
		t.Errorf("second = %q, %v; want same %q", again, err, tok)
	}
}

func TestEnsureLocalToken_RegeneratesInvalid(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "local-token"), []byte("garbage"), 0o600)
	tok, err := EnsureLocalToken(dir)
	if err != nil || len(tok) != 64 {
		t.Fatalf("token = %q, %v", tok, err)
	}
}
