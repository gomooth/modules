// 配置文件守护：仓库只跟踪 example 配置——CI 与测试进程不再依赖任何入库
// 配置文件（testhelper 程序化置位 + 约定环境变量），多余配置文件入库即红。
package archtest

import (
	"os/exec"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/testhelper"
)

// TestOnlyExampleConfigTracked storage/config 下被 git 跟踪的文件恰为
// config.example.toml 一份：本地重档（或自建重档 CI）经 TEST_REDIS_ADDR/
// PG_TEST_DSN 程序化置位基础设施差异，不需要任何专用配置档——重新入库的
// 配置文件（含 CI 专用档）都属零配置约定的破坏。
//
// 白名单（storage/.gitignore 的 !config/*.example.*）本身放行任意多份
// example 文件入库，本守护收紧为恰一份：新增第二份 example（如
// config.other.example.toml）能过白名单但会让本守护转红——放宽成多份
// 须显式改本守护的期望清单，让放宽成为有意决策而非静默溜入。
func TestOnlyExampleConfigTracked(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	cmd := exec.Command("git", "ls-files", "storage/config")
	cmd.Dir = root
	out, err := cmd.Output()
	require.NoError(t, err)

	var lines []string
	for _, line := range strings.Split(string(out), "\n") {
		if line = strings.TrimSpace(line); line != "" {
			lines = append(lines, line)
		}
	}
	assert.Equal(t, []string{"storage/config/config.example.toml"}, lines,
		"仓库只跟踪 example 配置")
}
