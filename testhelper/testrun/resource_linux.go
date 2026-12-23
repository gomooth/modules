//go:build linux

package main

import "os"

// memTotalBytes Linux 内存总量：/proc/meminfo 的 MemTotal 与 cgroup 限额取最小；
// 均不可知返回 0（内存基数退化为核数）
func memTotalBytes() uint64 {
	var total uint64
	if data, err := os.ReadFile("/proc/meminfo"); err == nil {
		total = parseMeminfo(data)
	}
	if limit := cgroupMemoryLimit(); limit > 0 && (total == 0 || limit < total) {
		total = limit
	}
	return total
}

// cgroupMemoryLimit cgroup 内存限额：先 v2 memory.max，回退 v1 memory.limit_in_bytes；
// 不限制或不可知返回 0
func cgroupMemoryLimit() uint64 {
	if data, err := os.ReadFile("/sys/fs/cgroup/memory.max"); err == nil {
		if v := parseCgroupLimit(data); v > 0 {
			return v
		}
	}
	if data, err := os.ReadFile("/sys/fs/cgroup/memory/memory.limit_in_bytes"); err == nil {
		if v := parseCgroupLimit(data); v > 0 {
			return v
		}
	}
	return 0
}
