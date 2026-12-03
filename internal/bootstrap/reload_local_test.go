package bootstrap

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/testhelper"
)

// TestReloadConfigReadsLocalFile 热重载读本地落盘文件（语义钉子）：
// reloadConfig 接本地路径——重解析+Swap 生效；解析失败（文件不存在）
// 返回错误且不 Swap（原子性）。
func TestReloadConfigReadsLocalFile(t *testing.T) {
	origPath, err := testhelper.ConfigPathOrExample()
	require.NoError(t, err)
	t.Cleanup(func() { _, _ = global.ParseConfig(origPath) })

	raw, err := os.ReadFile(origPath)
	require.NoError(t, err)

	dir := t.TempDir()
	local := filepath.Join(dir, "config.toml")
	levelRe := regexp.MustCompile(`(?m)^(\s*)level = "[^"]*"$`)
	require.Len(t, levelRe.FindAllString(string(raw), -1), 1, "example 应恰含一行日志级别")
	writeLevel := func(level string) {
		content := levelRe.ReplaceAllString(string(raw), "${1}level = \""+level+"\"")
		require.Contains(t, content, `level = "`+level+`"`)
		require.NoError(t, os.WriteFile(local, []byte(content), 0o644))
	}

	writeLevel("debug")
	_, err = global.ParseConfig(local)
	require.NoError(t, err)
	require.Equal(t, "debug", global.Config().App.Log.Level, "基线装载")

	// 修改本地文件 → 重载 → 新值生效（读本地磁盘，非重新解析原始路径）
	writeLevel("warn")
	require.NoError(t, reloadConfig(local))
	assert.Equal(t, "warn", global.Config().App.Log.Level, "重载应读本地文件新值")

	// 解析失败：返回错误且 Current 不换（原子性）
	before := global.Config().App.Log.Level
	assert.Error(t, reloadConfig(filepath.Join(dir, "no-such.toml")))
	assert.Equal(t, before, global.Config().App.Log.Level, "失败重载不得 Swap")
}

// TestBootWatcherUsesLocalFile 结构守护：Boot 头部一次性解析本地落盘
// 路径，watcher 回调与热重载统一用 localname（远程 URL 仅启动期下载
// 一次——回调若用原始 URL 会形成「事件→重下载→rename→新事件」自持
// 循环，且启动期 GetConfigFilename 双调多一次下载）。源文本对拍
// （archtest docs_promise 同款手法）。
func TestBootWatcherUsesLocalFile(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(root, "internal", "bootstrap", "app.go"))
	require.NoError(t, err)
	src := string(raw)

	assert.Contains(t, src, "return reloadConfig(localname)",
		"watcher 回调应重载本地落盘文件（reloadConfig(localname)），不得用原始配置名重下载")
	assert.NotContains(t, src, "reloadConfig(cnf.ConfigFilename)",
		"回调不得把原始 flag 值（可能为远程 URL）传进重载")
	assert.Equal(t, 1, strings.Count(src, "global.GetConfigFilename("),
		"Boot 内 GetConfigFilename 应恰一次（头部解析；watcher 块不得二次解析）")
}

// TestReloadConfigEmitsWarnings 热重载的配置告警经默认日志器输出（与应用
// 日志同一出口）：解析函数只返回告警，重载回调负责输出——出口不得回退到
// 解析期直接输出。
func TestReloadConfigEmitsWarnings(t *testing.T) {
	origPath, err := testhelper.ConfigPathOrExample()
	require.NoError(t, err)

	var buf bytes.Buffer
	saved := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	t.Cleanup(func() { slog.SetDefault(saved) })
	t.Cleanup(func() { _, _ = global.ParseConfig(origPath) })

	dir := t.TempDir()
	local := filepath.Join(dir, "config.toml")
	require.NoError(t, os.WriteFile(local, []byte("[app]\nid = \"x\"\n\n[server.admin.rate_limt]\nip_per_minute = 1\n"), 0o644))

	require.NoError(t, reloadConfig(local))
	assert.Contains(t, buf.String(), "server.admin.rate_limt.ip_per_minute", "重载告警应经默认日志器输出")
}
