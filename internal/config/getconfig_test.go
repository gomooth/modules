// Package config_test 验证 GetConfigFilename 的副作用边界：显式本地路径
// 快速返回零副作用（不建目录不落盘）；空路径且缺 config.toml 时报错并指
// 明起步操作（不自动复制 example、不落盘）。
package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
)

// chdirTmp 把进程 CWD 切到独立临时目录（隔离 storage 副作用），测试结束复位。
func chdirTmp(t *testing.T) string {
	t.Helper()

	orig, err := os.Getwd()
	require.NoError(t, err)
	t.Cleanup(func() { _ = os.Chdir(orig) })

	tmp := t.TempDir()
	require.NoError(t, os.Chdir(tmp))
	return tmp
}

// TestGetConfigFilenameFastPathNoSideEffect 显式本地路径走快速路径：
// 原样返回且 CWD 下不产生任何 storage 目录（查询零副作用——历史缺陷是
// 无条件先执行 storage.Disk("config").Path() 触发 MkdirAll）。
func TestGetConfigFilenameFastPathNoSideEffect(t *testing.T) {
	tmp := chdirTmp(t)

	src := filepath.Join(tmp, "exists.toml")
	require.NoError(t, os.WriteFile(src, []byte("app_env = \"test\"\n"), 0o644))

	got, remote, warnings, err := config.GetConfigFilename(src, config.RemoteOptions{})

	assert.NoError(t, err)
	assert.Equal(t, src, got, "显式本地路径应原样返回")
	assert.Nil(t, remote, "本地路径不应返回远程源")
	assert.Empty(t, warnings)
	_, statErr := os.Stat(filepath.Join(tmp, "storage"))
	assert.True(t, os.IsNotExist(statErr), "快速路径不应创建 storage 目录（查询零副作用）")
}

// TestGetConfigFilenameEmptyMissingFailsLoud 空路径且缺 config.toml 时报错
// 并指明起步操作（不自动复制 example）：错误含 mooth init、example 模板
// 路径、在 .env 设置 SECRET 的密钥注入方式与 -env=local 启动旗标，且不落盘
// config.toml。
func TestGetConfigFilenameEmptyMissingFailsLoud(t *testing.T) {
	tmp := chdirTmp(t)

	dir := filepath.Join(tmp, "storage", "config")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	example := filepath.Join(dir, "config.example.toml")
	require.NoError(t, os.WriteFile(example, []byte("# example marker\n"), 0o644))

	got, remote, warnings, err := config.GetConfigFilename("", config.RemoteOptions{})

	require.Error(t, err, "缺 config.toml 应报错而非静默复制 example")
	assert.Empty(t, got, "报错时不应返回路径")
	assert.Nil(t, remote)
	assert.Empty(t, warnings, "报错时不返回告警")
	assert.Contains(t, err.Error(), "mooth init", "错误应指明新建项目的脚手架入口")
	assert.Contains(t, err.Error(), "config.example.toml", "错误应指明手工起步的模板复制命令")
	assert.Contains(t, err.Error(), "SECRET", "密钥注入方式应指向 .env 的 SECRET——与 example 的变量形态一致")
	assert.NotContains(t, err.Error(), "设置 [app].secret", "example 的 secret 已是变量形态，不应再让人去改配置文件的密钥")
	assert.Contains(t, err.Error(), "-env=local", "错误应指明本地启动旗标")
	_, statErr := os.Stat(filepath.Join(tmp, "storage", "config", "config.toml"))
	assert.True(t, os.IsNotExist(statErr), "报错时不得自动落盘 config.toml")
}

// TestGetConfigFilenameDefaultPathPubKeyIgnored 空文件名走缺省路径（同样是
// 本地文件）且公钥非零：与显式本地路径快速路径同一告警——公钥写了不生效
// 须让人看见，不得因走了缺省分支就静默。
func TestGetConfigFilenameDefaultPathPubKeyIgnored(t *testing.T) {
	tmp := chdirTmp(t)

	dir := filepath.Join(tmp, "storage", "config")
	require.NoError(t, os.MkdirAll(dir, 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.example.toml"), []byte("# example marker\n"), 0o644))
	configPath := filepath.Join(dir, "config.toml")
	require.NoError(t, os.WriteFile(configPath, []byte("app_env = \"test\"\n"), 0o644))

	got, remote, warnings, err := config.GetConfigFilename("", config.RemoteOptions{PubKey: filepath.Join(tmp, "config.pub")})

	require.NoError(t, err)
	assert.Equal(t, filepath.Join("storage", "config", "config.toml"), got, "缺省路径应命中已存在的 config.toml")
	assert.Nil(t, remote)
	require.Len(t, warnings, 1, "缺省本地路径配公钥应出 ignored 告警")
	assert.Contains(t, warnings[0].Message, "-conf-pubkey ignored")
	assert.Contains(t, warnings[0].Message, "local path")
}

// TestGetConfigFilenameExplicitMissingNoCopy 显式路径不存在时仍原样返回：
// 不替用户复制 example、不建目录（防「手滑路径名被静默替换成默认配置」的惊讶面）。
func TestGetConfigFilenameExplicitMissingNoCopy(t *testing.T) {
	tmp := chdirTmp(t)

	missing := filepath.Join(tmp, "nope.toml")

	got, remote, _, err := config.GetConfigFilename(missing, config.RemoteOptions{})

	assert.NoError(t, err)
	assert.Equal(t, missing, got, "显式缺失路径应原样返回")
	assert.Nil(t, remote)
	_, statErr := os.Stat(missing)
	assert.True(t, os.IsNotExist(statErr), "不得替用户落盘该路径")
}
