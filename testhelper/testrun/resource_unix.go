//go:build darwin || linux

package main

import (
	"os"
	"os/exec"
	"syscall"

	"golang.org/x/sys/unix"
)

// diskSpace 路径所在文件系统的总量与可用量；拿不到返回 false（跳过磁盘卫生分支）
func diskSpace(path string) (fsSpace, bool) {
	var st unix.Statfs_t
	if err := unix.Statfs(path, &st); err != nil {
		return fsSpace{}, false
	}
	bs := uint64(st.Bsize)
	return fsSpace{total: st.Blocks * bs, avail: st.Bavail * bs}, true
}

// pidAlive 探测进程存活：kill 0 只探权限不投递信号；ESRCH 即不存在，EPERM 视为存在。
// pid<=0（含目录名解析出的异常值）不探测，按不存活处理。
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	switch unix.Kill(pid, 0) {
	case nil, unix.EPERM:
		return true
	default:
		return false
	}
}

// parentProcAttr 子进程独立成组，终止信号由本进程转发整组
func parentProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{Setpgid: true}
}

// forwardSignals 需要转发给子进程组的终止信号
func forwardSignals() []os.Signal {
	return []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGQUIT}
}

// killGroup 向子进程所在进程组投递信号（负 pid 即组 id；组已消亡时静默）
func killGroup(pid int, sig os.Signal) {
	if s, ok := sig.(syscall.Signal); ok {
		_ = unix.Kill(-pid, s)
	}
}

// signaledExitCode 子进程被信号终止时按 shell 惯例给 128+信号值；非信号终止返回 -1
func signaledExitCode(exitErr *exec.ExitError) int {
	if ws, ok := exitErr.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
		return 128 + int(ws.Signal())
	}
	return -1
}
