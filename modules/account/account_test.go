package account

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/internal/config"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestDBPrecheck 验证模块数据库连接的启动期预检（连接配置错误应在
// 启动期报明确错误，而非潜伏到首个请求 nil panic——终审 Important #1）。
func TestDBPrecheck(t *testing.T) {
	saved := config.Current().Modules
	t.Cleanup(func() { config.Current().Modules = saved })

	// 连接名配置错 → 预检报错
	config.Current().Modules = map[string]config.ModuleConfig{
		"account": {DBConnect: "not-exist"},
	}
	assert.Error(t, dbPrecheck(), "错误连接名应启动期报错")

	// 正确连接名 → 预检通过
	config.Current().Modules = map[string]config.ModuleConfig{
		"account": {DBConnect: "platform"},
	}
	assert.NoError(t, dbPrecheck())
}
