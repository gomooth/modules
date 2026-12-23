// Package testhelper_test 验证测试环境标识的注入时机契约：环境标识在解析
// 配置之前作为启动期输入传入，config.<env>.toml 覆盖层随测试档位被发现，
// 行为与真实进程一致。
package testhelper_test

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/testhelper"
)

// TestSetupEnvDrivesOverlayDiscovery SetupOptions.Env 应在解析前作为启动期
// 环境标识传入加载链：主文件同目录的 config.test.toml 覆盖层随 test 档位
// 被发现并叠加（Name 取覆盖层取值），[app].env 即该环境标识。解析后直接
// 改写 App.Env 的形态发现不了覆盖层——那是本用例守护的回归点。
func TestSetupEnvDrivesOverlayDiscovery(t *testing.T) {
	tmp := t.TempDir()
	base := fmt.Sprintf(`[app]
name = "base"

[app.log]
dir = "storage/logs"

[server.user]
addr = ":8000"

[[data.persistent.connects]]
name = "platform"
type = "sqlite"
dsn = %q
`, filepath.Join(tmp, "x.db"))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "config.toml"), []byte(base), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "config.test.toml"), []byte(`[app]
name = "overlay"
`), 0o644))

	t.Cleanup(global.ResetForTest)

	require.NoError(t, testhelper.SetupTestWithOptions(testhelper.SetupOptions{
		ConfigPath: filepath.Join(tmp, "config.toml"),
		Env:        "test",
		WithDB:     false,
	}))

	assert.Equal(t, "overlay", global.Config().App.Name, "test 档覆盖层应被叠加，App.Name 取覆盖层取值")
	assert.Equal(t, "test", global.Config().App.Env, "启动期环境标识应写入最终配置的 [app].env")
}

// TestSetupIgnoresDotenvNextToConfig 测试进程禁用 .env：主文件同目录的 .env
// （开发者本机按快速开始一定存在）不泄进测试——变量引用取不到它的值，它的
// <前缀>_APP_ENV 也不翻转测试档位。
func TestSetupIgnoresDotenvNextToConfig(t *testing.T) {
	t.Setenv("QST_ENV_PREFIX", "")
	// 夹具无 platform 连接：PG 档下 applyInfraOverrides 找不到即报错；本用例只验 .env 隔离，与方言档无关
	t.Setenv("PG_TEST_DSN", "")
	tmp := t.TempDir()
	base := `[app]
name = "${DOTENV_LEAK}"

[app.log]
dir = "storage/logs"

[server.user]
addr = ":8000"
`
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "config.toml"), []byte(base), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, "config.prod.toml"), []byte("[app]\nname = \"prod-overlay\"\n"), 0o644))
	require.NoError(t, os.WriteFile(filepath.Join(tmp, ".env"), []byte("DOTENV_LEAK=leaked\nQST_APP_ENV=prod\n"), 0o644))

	t.Cleanup(global.ResetForTest)

	require.NoError(t, testhelper.SetupTestWithOptions(testhelper.SetupOptions{
		ConfigPath: filepath.Join(tmp, "config.toml"),
		Env:        "",
		WithDB:     false,
	}))

	assert.Empty(t, global.Config().App.Name, "同目录 .env 的变量不得泄进测试进程")
	assert.Empty(t, global.Config().App.Env, "同目录 .env 的 <前缀>_APP_ENV 不得翻转测试档位")
}
