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

// TestExampleSecretAnchorsDefault example 出厂 secret 与
// DefaultExampleSecret 常量同源锚：example 更新默认值而常量未跟时，prod
// 弱凭据闸对新默认静默失效（fail-secure 防呆哑火于最需要时）——钉子
// 先于发版红。
func TestExampleSecretAnchorsDefault(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	raw, err := os.ReadFile(filepath.Join(root, "storage", "config", "config.example.toml"))
	require.NoError(t, err)

	cnf, _, err := config.ParseConfig(raw)
	require.NoError(t, err)
	assert.Equal(t, config.DefaultExampleSecret, cnf.App.Secret,
		"example 出厂 secret 与 DefaultExampleSecret 常量须同源（弱凭据闸锚点）")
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
