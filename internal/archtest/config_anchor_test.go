// 配置出厂值锚守护：跨文件一致性对拍（example↔常量）——漂移在此先红。
package archtest

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/testhelper"
)

// TestExampleSecretUsesVariableNotLiteral example 的 secret 必须是变量形态：
// 原文写作 `secret = "${SECRET}"`、解析后 App.Secret 为空——example 不得携带
// 字面密钥（明文随模板公开，等于密钥失效）；`DefaultExampleSecret` 常量与
// `validate` 的弱凭据闸保持不动，拦的是存量配置里的出厂字面值。
func TestExampleSecretUsesVariableNotLiteral(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(root, "storage", "config", "config.example.toml"))
	require.NoError(t, err)

	assert.Contains(t, string(raw), `secret = "${SECRET}"`,
		"example 的 secret 应写作变量引用，不得携带字面密钥")
	t.Setenv("SECRET", "")
	cnf, _, err := config.ParseConfig(raw)
	require.NoError(t, err)
	assert.Empty(t, cnf.App.Secret, "example 的 secret 在未设置 SECRET 时应解析为空（变量形态）")
}

// TestExampleJobTimeoutAnchorsDefault 样例配置 [job].timeout 与
// config.DefaultJobTimeout 同源锚。
func TestExampleJobTimeoutAnchorsDefault(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(root, "storage", "config", "config.example.toml"))
	require.NoError(t, err)

	cnf, _, err := config.ParseConfig(raw)
	require.NoError(t, err)
	require.NotNil(t, cnf.Job.Timeout, "样例配置应显式写出 [job].timeout")
	assert.Equal(t, config.DefaultJobTimeout, time.Duration(*cnf.Job.Timeout)*time.Second)
}

// TestExampleStdoutOnlyDefaultsFalse 样例配置 [app.log].stdout_only 出厂锚：
// 解析后为 false（缺省落盘文件形态不变），漂移在此先红。
func TestExampleStdoutOnlyDefaultsFalse(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(root, "storage", "config", "config.example.toml"))
	require.NoError(t, err)

	cnf, _, err := config.ParseConfig(raw)
	require.NoError(t, err)
	assert.False(t, cnf.App.Log.StdoutOnly, "样例配置 stdout_only 应出厂为 false（缺省落盘形态不变）")
}
