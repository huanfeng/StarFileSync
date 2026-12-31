package api

import "golang.org/x/sys/windows"

// listDrives 返回现有盘符（如 "C:"、"D:"）。只读取盘符位图，不访问磁盘，断开的网络盘不会造成等待。
func listDrives() ([]string, error) {
	mask, err := windows.GetLogicalDrives()
	if err != nil {
		return nil, err
	}
	return drivesFromMask(mask), nil
}
