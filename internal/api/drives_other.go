//go:build !windows

package api

import "errors"

func listDrives() ([]string, error) { return nil, errors.New("当前系统没有盘符") }
