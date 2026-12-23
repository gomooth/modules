//go:build windows

package testhelper

// processAlive Windows 无 kill(2) 语义，恒返回 false：锁残留一律按无持有者
// 处理（Windows 仅保障本包可编译，运行面为 POSIX，见 spawn.go）。
func processAlive(pid int) bool { return false }
