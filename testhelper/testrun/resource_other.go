//go:build !darwin && !linux

package main

import (
	"os"
	"os/exec"
	"syscall"
)

// memTotalBytes 未知平台返回 0：内存基数退化为核数
func memTotalBytes() uint64 { return 0 }

// diskSpace 未知平台拿不到文件系统余量：返回 false 跳过磁盘卫生分支
func diskSpace(path string) (fsSpace, bool) { return fsSpace{}, false }

// pidAlive 未知平台无法探测进程：一律视为存活（pid<=0 除外），槽位清理交给超龄自愈
func pidAlive(pid int) bool { return pid > 0 }

// parentProcAttr 未知平台不设进程组
func parentProcAttr() *syscall.SysProcAttr { return nil }

// forwardSignals 未知平台只认中断
func forwardSignals() []os.Signal { return []os.Signal{os.Interrupt} }

// killGroup 未知平台无进程组语义，忽略
func killGroup(pid int, sig os.Signal) {}

// signaledExitCode 未知平台无法识别信号终止：返回 -1 走通用退出码
func signaledExitCode(exitErr *exec.ExitError) int { return -1 }
