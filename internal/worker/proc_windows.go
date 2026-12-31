package worker

import "syscall"

// createNoWindow：引擎没有可继承的控制台时，避免每次备份弹出一个窗口。
const createNoWindow = 0x08000000

func sysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{CreationFlags: createNoWindow}
}
