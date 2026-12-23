//go:build !windows

package testhelper

import (
	"errors"
	"syscall"
)

// processAlive 以信号 0 探测 pid 是否指向存活进程。pid <= 0 非法（kill 语义
// 里 0/负值是进程组广播），按不存活处理；调用方对 pid 文件缺失/形态异常另有
// 「按活处理」的保守兜底，不走本判定。
func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	// nil=存活；EPERM=存活但非本用户（共享 /tmp 场景同样不算死）
	return err == nil || errors.Is(err, syscall.EPERM)
}
