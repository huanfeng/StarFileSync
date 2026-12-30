// Package config 负责加载 starfilesync 的运行配置（命令行参数 + 环境变量）。
package config

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	defaultPort   = "8730"
	dockerDataDir = "/data"
)

// Config 是 starfilesync 的运行配置。
type Config struct {
	DataDir  string
	Listen   string
	NodeName string
}

// Load 解析命令行参数；getenv 注入环境变量读取。优先级：命令行 > 环境变量
// （STARFILESYNC_DATA_DIR、STARFILESYNC_LISTEN、STARFILESYNC_NODE_NAME）> 默认值；
// STARFILESYNC_IN_DOCKER=1 时默认值按容器环境取。
func Load(args []string, getenv func(string) string) (Config, error) {
	inDocker := getenv("STARFILESYNC_IN_DOCKER") == "1"

	defListen := "127.0.0.1:" + defaultPort
	defDataDir := getenv("STARFILESYNC_DATA_DIR")
	var dirErr error
	if inDocker {
		defListen = "0.0.0.0:" + defaultPort
	}
	if defDataDir == "" && inDocker {
		defDataDir = dockerDataDir
	} else if defDataDir == "" {
		var base string
		if base, dirErr = os.UserConfigDir(); dirErr == nil {
			defDataDir = filepath.Join(base, "starfilesync")
		}
	}
	if v := getenv("STARFILESYNC_LISTEN"); v != "" {
		defListen = v
	}
	defNode := getenv("STARFILESYNC_NODE_NAME")
	if defNode == "" {
		defNode, _ = os.Hostname()
	}

	var c Config
	fs := flag.NewFlagSet("starfilesync", flag.ContinueOnError)
	fs.StringVar(&c.DataDir, "data-dir", defDataDir, "数据目录")
	fs.StringVar(&c.Listen, "listen", defListen, "监听地址")
	fs.StringVar(&c.NodeName, "node-name", defNode, "节点名（默认取主机名）")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if c.DataDir == "" && dirErr != nil {
		return Config{}, fmt.Errorf("确定默认数据目录失败（请用 --data-dir 指定）: %w", dirErr)
	} else if c.DataDir == "" {
		return Config{}, errors.New("数据目录不能为空")
	}
	return c, nil
}

// InitialPassword 返回预设的管理员初始密码：STARFILESYNC_ADMIN_PASSWORD，或
// STARFILESYNC_ADMIN_PASSWORD_FILE 指向的文件内容（去掉末尾换行）。都没有则为空。
func InitialPassword(getenv func(string) string) (string, error) {
	if v := getenv("STARFILESYNC_ADMIN_PASSWORD"); v != "" {
		return v, nil
	}
	f := getenv("STARFILESYNC_ADMIN_PASSWORD_FILE")
	if f == "" {
		return "", nil
	}
	b, err := os.ReadFile(f)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil // 设好密码后用户可以删掉这个文件
	}
	if err != nil {
		return "", fmt.Errorf("读取初始密码文件: %w", err)
	}
	return strings.TrimRight(string(b), "\r\n"), nil
}

// EnsureDataDir 创建数据目录，权限 0700。
func (c Config) EnsureDataDir() error {
	if err := os.MkdirAll(c.DataDir, 0o700); err != nil {
		return fmt.Errorf("创建数据目录 %s 失败: %w", c.DataDir, err)
	}
	// MkdirAll 受 umask 影响，且目录可能已存在，显式收紧权限。
	if err := os.Chmod(c.DataDir, 0o700); err != nil {
		return fmt.Errorf("设置数据目录权限失败: %w", err)
	}
	return nil
}

// DBPath 返回 SQLite 文件路径。
func (c Config) DBPath() string { return filepath.Join(c.DataDir, "starfilesync.db") }

// RepoConfigDir 返回仓库配置目录。
func (c Config) RepoConfigDir() string { return filepath.Join(c.DataDir, "repos") }
