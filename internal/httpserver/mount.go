package httpserver

import (
	"fmt"

	"github.com/gin-gonic/gin"

	"server-api/internal/registry"
)

// MountPortMiddlewares 挂载某端口经 registry 注册的面级中间件（机制与
// Runner 的 Routes 挂载循环同族——面级件先于一切面路由注册，B 波 spec D4：
// gin Use 只对后续路由生效，顺序即覆盖面）。factory 在装配期调用，
// 返回 nil 的件跳过（配置门控禁用语义）。空注册 = 装配异常（account 为
// 面级件唯一注册者、模板标配模块）——启动期 panic 报错，绝不静默裸奔
// （rate_limiter panic 先例）。
func MountPortMiddlewares(r *gin.Engine, port registry.Port) {
	factories := registry.PortMiddlewares(port)
	if len(factories) == 0 {
		panic(fmt.Sprintf("面级中间件未注册（端口 %s）：account 模块未装配？检查 modules/modules.go 清单", port))
	}
	for _, factory := range factories {
		for _, h := range factory() {
			r.Use(h)
		}
	}
}
