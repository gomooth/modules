//go:build darwin || linux

package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestListProcessesIncludesSelf 真实进程表里应能看见自己；ps 不可用时报错而非空表。
func TestListProcessesIncludesSelf(t *testing.T) {
	procs, err := listProcesses()
	require.NoError(t, err)
	self := os.Getpid()
	found := false
	for _, p := range procs {
		if p.pid == self {
			found = true
		}
	}
	assert.True(t, found, "进程表应包含本进程 pid %d", self)
}
