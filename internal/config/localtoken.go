package config

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const localTokenFile = "local-token"

// EnsureLocalToken 返回 <dataDir>/local-token 中的本机令牌（64 个 hex 字符）；
// 文件不存在或内容不合法时生成新令牌，文件权限 0600。令牌不得写入日志。
func EnsureLocalToken(dataDir string) (string, error) {
	path := filepath.Join(dataDir, localTokenFile)
	if b, err := os.ReadFile(path); err == nil {
		if tok := strings.TrimSpace(string(b)); validToken(tok) {
			_ = os.Chmod(path, 0o600)
			return tok, nil
		}
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("生成本机令牌: %w", err)
	}
	tok := hex.EncodeToString(raw)
	if err := os.WriteFile(path, []byte(tok), 0o600); err != nil {
		return "", fmt.Errorf("写入本机令牌: %w", err)
	}
	if err := os.Chmod(path, 0o600); err != nil { // 文件已存在时 WriteFile 不改权限
		return "", err
	}
	return tok, nil
}

func validToken(s string) bool {
	if len(s) != 64 {
		return false
	}
	_, err := hex.DecodeString(s)
	return err == nil
}
