package bootstrap

import (
	"bytes"
	"context"
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/secrets"
	"server-api/internal/telemetry"
	"server-api/testhelper"
)

// TestInitializeSecrets 启动期接线：initialize 在解析配置后把 [app].encryption_key
// 交给 secrets.Init——非法密钥（非 32 字节随机数的 base64）启动即报错（不带着
// 不可用的凭证加密跑起来）；合法密钥启动成功后即可加解密往返。
//
// 夹具：initialize 会重载配置文件并整体替换内存态配置（直接改 global.Config()
// 不生效），故把样例配置复制到临时目录、encryption_key 行改为变量引用形态，
// 子用例经 TEST_PROBE_KEY 注入非法/合法取值；数据段保持样例的 sqlite 形态
// （DSN 经 DB_DSN 指向临时目录），不依赖 redis 等外部设施。
func TestInitializeSecrets(t *testing.T) {
	// 用例自持初始态：测试进程启动时已按 testhelper 注入缺省密钥（配置未提供
	// [app].encryption_key 时的测试基建行为），而非法密钥报错后不清除既有状态
	// ——不复位的话，「非法密钥启动报错」子用例对 Configured 的断言就取决于
	// 用例执行顺序（-count 复跑迭代同理）。
	secrets.ResetForTest()

	// initialize 成功路径会注册 DB / trace 的 Release 钩子——直接调 initialize
	// 不经 Boot / Command 的收尾释放，由本用例释放后复位全局态并重建 trace
	// provider（command_test 同款清理）。释放错误不作断言：设施钩子共用底层
	// 客户端，后执行的钩子会报 client is closed（Boot 的 failRelease 同样只记日志）。
	t.Cleanup(func() {
		releaseCtx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_ = global.Release(releaseCtx)
		secrets.ResetForTest()
		global.ResetForTest()
		config.Current().App.Trace = config.Trace{Enabled: true, SampleRatio: 1}
		if err := telemetry.Init(); err != nil {
			t.Errorf("用例后重建 trace provider 失败（后续 span 断言将失效）: %v", err)
		}
	})

	// 样例配置复制到临时目录，encryption_key 行改为变量引用形态：样例原行带
	// 「缺省空值」后缀，环境注入进不来，须换成无缺省引用才能被子用例驱动
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(root, "storage", "config", "config.example.toml"))
	require.NoError(t, err, "样例配置应随仓可读")
	baseLine := `encryption_key = "${ENCRYPTION_KEY:-}"`
	require.Contains(t, string(raw), baseLine, "样例配置应含待改的 encryption_key 行（模板漂移时同步更新本用例）")
	replaced := strings.Replace(string(raw), baseLine, `encryption_key = "${TEST_PROBE_KEY}"`, 1)

	cfgPath := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(cfgPath, []byte(replaced), 0o644))

	// sqlite DSN 指向临时目录：数据库文件不落仓库 storage 目录，复跑/并行互不见
	t.Setenv("DB_DSN", filepath.Join(t.TempDir(), "probe.db"))

	t.Run("非法密钥启动报错", func(t *testing.T) {
		t.Setenv("TEST_PROBE_KEY", "not-base64!!")

		_, _, err := initialize(Param{}, []string{cfgPath})

		require.Error(t, err, "非法密钥应使启动失败")
		assert.ErrorContains(t, err, "init secrets failed")
		assert.False(t, secrets.Configured())
	})

	t.Run("合法密钥启用凭证加密", func(t *testing.T) {
		key := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{7}, 32))
		t.Setenv("TEST_PROBE_KEY", key)

		_, _, err := initialize(Param{}, []string{cfgPath})
		require.NoError(t, err)

		assert.True(t, secrets.Configured(), "启动后密钥应已注入 secrets")
		ciphertext, err := secrets.Encrypt("credential")
		require.NoError(t, err)
		got, err := secrets.Decrypt(ciphertext)
		require.NoError(t, err)
		assert.Equal(t, "credential", got)
	})
}
