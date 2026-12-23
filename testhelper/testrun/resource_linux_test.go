//go:build linux

package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMemTotalLinux(t *testing.T) {
	require.Greater(t, memTotalBytes(), uint64(0), "/proc/meminfo 应可读出内存总量")
}
