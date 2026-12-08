// Command wfs 是 wind-filesync 的入口。
package main

import (
	"fmt"
	"os"

	"github.com/huanfeng/wind-filesync/internal/config"
)

func main() {
	cfg, err := config.Load(os.Args[1:], os.Getenv)
	if err != nil {
		fmt.Fprintln(os.Stderr, "配置错误:", err)
		os.Exit(2)
	}
	fmt.Println("wfs 监听地址:", cfg.Listen)
}
