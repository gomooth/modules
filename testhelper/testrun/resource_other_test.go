//go:build !darwin && !linux

package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMemTotalUnknownPlatform(t *testing.T) {
	require.Equal(t, uint64(0), memTotalBytes(), "未知平台内存总量应返回 0")
}

func TestDiskSpaceUnknownPlatform(t *testing.T) {
	_, ok := diskSpace(os.TempDir())
	require.False(t, ok, "未知平台应返回未知，跳过磁盘分支")
}

func TestPidAliveUnknownPlatform(t *testing.T) {
	require.True(t, pidAlive(999999), "未知平台无法探测进程，一律视为存活")
}
