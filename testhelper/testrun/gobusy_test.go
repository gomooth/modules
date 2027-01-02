package main

import (
	"errors"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestParsePsOutput(t *testing.T) {
	// macOS 的 comm 是可执行文件全路径、可含空格；Linux 是进程名
	out := "  101   501     1 /Users/royee/.local/go-versions/go@1.27/bin/go\n" +
		"  202   501   101 compile\n" +
		"  303   501   101 /Applications/GoLand.app/Contents/plugins/go-plugin/lib/dlv/mac/aarch64/dlv\n" +
		"  404     0     1 link\n"
	procs, err := parsePsOutput(out)
	require.NoError(t, err)
	require.Len(t, procs, 4)
	assert.Equal(t, procEntry{pid: 101, ppid: 1, uid: 501, name: "/Users/royee/.local/go-versions/go@1.27/bin/go"}, procs[0])
	assert.Equal(t, "compile", procs[1].name)
	assert.Equal(t, "/Applications/GoLand.app/Contents/plugins/go-plugin/lib/dlv/mac/aarch64/dlv", procs[2].name, "含空格路径整体为进程名")
	assert.Equal(t, procEntry{pid: 404, ppid: 1, uid: 0, name: "link"}, procs[3])
	_, err = parsePsOutput("garbage\n")
	assert.Error(t, err, "非数值字段应报错")
	procs, err = parsePsOutput("")
	require.NoError(t, err)
	assert.Empty(t, procs, "空输出是空表不是错误")
}

func TestParsePsOutputSpacedPath(t *testing.T) {
	// 精确名匹配的是路径末段：IDE 自带工具链的路径含空格（"Application Support"），末段仍是 go——
	// 解析若在空格处截断，末段变成 "Support"，守卫就漏判这个正在跑的 go
	out := "  77  501     1 /Users/u/Library/Application Support/JetBrains/GoLand2024.1/go/bin/go\n"
	procs, err := parsePsOutput(out)
	require.NoError(t, err)
	require.Len(t, procs, 1)
	assert.Equal(t, "/Users/u/Library/Application Support/JetBrains/GoLand2024.1/go/bin/go", procs[0].name)
	assert.True(t, goToolchainBusy(procs, nil, os.Getpid(), 501), "含空格路径的 go 必须判忙")
}

func TestAncestorPids(t *testing.T) {
	procs := []procEntry{
		{pid: 10, ppid: 5, uid: 501, name: "testrun"},
		{pid: 5, ppid: 4, uid: 501, name: "go"}, // go run 父进程
		{pid: 4, ppid: 1, uid: 501, name: "sh"},
		{pid: 1, ppid: 0, uid: 0, name: "launchd"},
		{pid: 99, ppid: 1, uid: 501, name: "go"}, // 别的 go
	}
	got := ancestorPids(procs, 10)
	assert.Equal(t, map[int]bool{10: true, 5: true, 4: true, 1: true}, got, "祖先链含自身与到根的每一级")
}

func TestGoToolchainBusy(t *testing.T) {
	const self, uid = 10, 501
	ancestorGo := []procEntry{{pid: 10, ppid: 5, uid: uid}, {pid: 5, ppid: 1, uid: uid, name: "go"}}
	otherGo := []procEntry{{pid: 10, ppid: 1, uid: uid}, {pid: 77, ppid: 1, uid: uid, name: "go"}}
	otherCompile := []procEntry{{pid: 10, ppid: 1, uid: uid}, {pid: 88, ppid: 1, uid: uid, name: "/path/to/compile"}}
	otherLink := []procEntry{{pid: 10, ppid: 1, uid: uid}, {pid: 89, ppid: 1, uid: uid, name: "link"}}
	otherUid := []procEntry{{pid: 10, ppid: 1, uid: uid}, {pid: 66, ppid: 1, uid: 0, name: "go"}}
	nearName := []procEntry{{pid: 10, ppid: 1, uid: uid}, {pid: 55, ppid: 1, uid: uid, name: "gopls"}}
	renamed := []procEntry{{pid: 10, ppid: 1, uid: uid}, {pid: 44, ppid: 1, uid: uid, name: "go1.27.4"}}

	assert.False(t, goToolchainBusy(ancestorGo, nil, self, uid), "go run 祖先进程不算")
	assert.True(t, goToolchainBusy(otherGo, nil, self, uid), "同 uid 的别的 go 算")
	assert.True(t, goToolchainBusy(otherCompile, nil, self, uid), "compile 按末段精确匹配")
	assert.True(t, goToolchainBusy(otherLink, nil, self, uid), "link 算")
	assert.False(t, goToolchainBusy(otherUid, nil, self, uid), "别的 uid 不算")
	assert.False(t, goToolchainBusy(nearName, nil, self, uid), "gopls 不算（精确名）")
	assert.False(t, goToolchainBusy(renamed, nil, self, uid), "go1.27.4 不算（精确名；已知取舍）")
	assert.True(t, goToolchainBusy(nil, errors.New("ps: not found"), self, uid), "进程表拿不到一律判忙")
}
