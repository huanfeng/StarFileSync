// Package config 负责加载 starfilesync 的运行配置（命令行参数 + 环境变量）。
package config

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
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

// Load 解析命令行参数；getenv 注入环境变量读取（仅 STARFILESYNC_IN_DOCKER=1 用于判断 Docker）。
func Load(args []string, getenv func(string) string) (Config, error) {
	inDocker := getenv("STARFILESYNC_IN_DOCKER") == "1"

	defListen := "127.0.0.1:" + defaultPort
	defDataDir := ""
	if inDocker {
		defListen = "0.0.0.0:" + defaultPort
		defDataDir = dockerDataDir
	} else {
		base, err := os.UserConfigDir()
		if err != nil {
			return Config{}, fmt.Errorf("确定默认数据目录失败（请用 --data-dir 指定）: %w", err)
		}
		defDataDir = filepath.Join(base, "starfilesync")
	}
	defNode, _ := os.Hostname()

	var c Config
	fs := flag.NewFlagSet("starfilesync", flag.ContinueOnError)
	fs.StringVar(&c.DataDir, "data-dir", defDataDir, "数据目录")
	fs.StringVar(&c.Listen, "listen", defListen, "监听地址")
	fs.StringVar(&c.NodeName, "node-name", defNode, "节点名（默认取主机名）")
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	return c, nil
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
