package global

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/internal/config"
)

// TestEnvClassifies 环境标识锚（docs/configuration.md「环境变量」）：环境
// 判定读 [app].env 配置值（prod/local/test，大小写不敏感），不读 APP_ENV
// 环境变量——prod 判定驱动 CORS fail-secure 等安全缺省。未识别的取值（未
// 配置、拼错）按生产形态处理：只有显式的本地与测试才是非生产。
func TestEnvClassifies(t *testing.T) {
	saved := config.Current().App.Env
	t.Cleanup(func() { config.Current().App.Env = saved })

	for _, tc := range []struct {
		value   string
		isProd  bool
		isLocal bool
		isTest  bool
	}{
		{"prod", true, false, false},
		{"Production", true, false, false},
		{"local", false, true, false},
		{"LOCALHOST", false, true, false},
		{"test", false, false, true},
		{"QA", false, false, true},
		{"dev", true, false, false},
		{"staging", true, false, false},
		{"prodn", true, false, false},
		{"", true, false, false},
	} {
		config.Current().App.Env = tc.value
		assert.Equal(t, tc.isProd, Env().IsProd(), "env=%q 的 prod 判定", tc.value)
		assert.Equal(t, tc.isLocal, Env().IsLocal(), "env=%q 的 local 判定", tc.value)
		assert.Equal(t, tc.isTest, Env().IsTest(), "env=%q 的 test 判定", tc.value)
	}
}

// TestEnvIgnoresAppEnvVariable 否定面：环境标识不读 APP_ENV 环境变量
// （docs/configuration.md「环境变量」口径——设了也无效，只有 [app].env
// 配置值参与判定）。
func TestEnvIgnoresAppEnvVariable(t *testing.T) {
	t.Setenv("APP_ENV", "prod")

	saved := config.Current().App.Env
	config.Current().App.Env = "local"
	t.Cleanup(func() { config.Current().App.Env = saved })

	assert.False(t, Env().IsProd(), "APP_ENV=prod 不应影响判定——环境标识只读 [app].env")
	assert.True(t, Env().IsLocal())
}
