package account

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"server-api/internal/config"
)

// TestFaceMiddlewareConfigGate 面级件工厂配置门控（终审 Minor #2 补自动化）：
// [server.<port>].cache.enabled=false → 工厂返回 nil（不挂载）；true → 返回
// 非空链（挂载归位端口装配后门控语义原样——B 波 spec D4）。
func TestFaceMiddlewareConfigGate(t *testing.T) {
	t.Run("user", func(t *testing.T) {
		enabled := &config.Current().Server.User.Cache.Enabled
		old := *enabled
		t.Cleanup(func() { *enabled = old })

		*enabled = false
		assert.Nil(t, userFaceMiddleware(), "门控关闭：user 面 factory 应返回 nil")

		*enabled = true
		assert.Len(t, userFaceMiddleware(), 1, "门控开启：user 面 factory 应返回 HTTPCache 单件链")
	})

	t.Run("admin", func(t *testing.T) {
		enabled := &config.Current().Server.Admin.Cache.Enabled
		old := *enabled
		t.Cleanup(func() { *enabled = old })

		*enabled = false
		assert.Nil(t, adminFaceMiddleware(), "门控关闭：admin 面 factory 应返回 nil")

		*enabled = true
		assert.Len(t, adminFaceMiddleware(), 1, "门控开启：admin 面 factory 应返回 HTTPCache 单件链")
	})
}
