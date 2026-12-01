// Package testhelper_test 验证 setup 的 CWD 锚定契约：集成档初始化把进程
// CWD 切到项目根，所有相对路径（共享包 storageRoot、框架 logger 默认路径、
// 重解析后的相对 log.dir）统一解析到根（spec 2026-11-28 §方案 1）。
package testhelper_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// TestSetupChdirToProjectRoot setup 成功后进程 CWD 应等于项目根
// （go test 起点 CWD 是测试包目录，历史行为是不切换——游离 storage 根源之一）。
func TestSetupChdirToProjectRoot(t *testing.T) {
	require.NoError(t, testhelper.SetupTest())

	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	cwd, err := os.Getwd()
	require.NoError(t, err)
	assert.Equal(t, root, cwd, "setup 后进程 CWD 应为项目根")
}

// TestSetupIdempotentRepeatCalls 用例级重复 setup（telemetry/httpserver/lang
// 先例：每个用例各自调 SetupTest）幂等不报错——chdir 到同一路径无副作用叠加。
func TestSetupIdempotentRepeatCalls(t *testing.T) {
	require.NoError(t, testhelper.SetupTest())
	require.NoError(t, testhelper.SetupTest())
}
