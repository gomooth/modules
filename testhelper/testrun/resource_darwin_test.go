//go:build darwin

package main

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestMemTotalDarwin(t *testing.T) {
	require.Greater(t, memTotalBytes(), uint64(0), "hw.memsize 应可读出物理内存总量")
}
