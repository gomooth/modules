//go:build darwin

package main

import "golang.org/x/sys/unix"

// memTotalBytes 物理内存总量（hw.memsize，字节）；读取失败返回 0
func memTotalBytes() uint64 {
	v, err := unix.SysctlUint64("hw.memsize")
	if err != nil {
		return 0
	}
	return v
}
