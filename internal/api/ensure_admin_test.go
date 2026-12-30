package api

import (
	"context"
	"path/filepath"
	"testing"

	"golang.org/x/crypto/bcrypt"

	"github.com/huanfeng/starfilesync/internal/store"
)

func TestEnsureAdmin(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "a.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	ctx := context.Background()
	if set, err := EnsureAdmin(ctx, st, ""); set || err != nil {
		t.Fatalf("空密码不应写入：%v %v", set, err)
	}
	if _, err := EnsureAdmin(ctx, st, "short"); err == nil {
		t.Fatal("过短的密码应报错")
	}
	if set, err := EnsureAdmin(ctx, st, "first-password"); !set || err != nil {
		t.Fatalf("首次应写入：%v %v", set, err)
	}
	if set, err := EnsureAdmin(ctx, st, "second-password"); set || err != nil {
		t.Fatalf("已设置过不应覆盖：%v %v", set, err)
	}
	h, _ := st.GetSetting(ctx, adminHashKey)
	if bcrypt.CompareHashAndPassword([]byte(h), []byte("first-password")) != nil {
		t.Fatal("密码被改动")
	}
}
