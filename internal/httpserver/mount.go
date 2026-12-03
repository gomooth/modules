package httpserver

import (
	"github.com/gin-gonic/gin"

	"server-api/internal/registry"
)

// MountPortMiddlewares 挂载某端口经 registry 注册的面级中间件（机制与
// Runner 的 Routes 挂载循环同族——面级件先于一切面路由注册：
// gin Use 只对后续路由生效，顺序即覆盖面）。factory 在装配期调用，
// 返回 nil 的件跳过（配置门控禁用语义）。空注册 = 该端口无面级件、
// 不挂任何件（是否有面级件由各模块登记决定——如缓存未启用时用户端端口为零）。
func MountPortMiddlewares(r *gin.Engine, port registry.Port) {
	for _, factory := range registry.PortMiddlewares(port) {
		for _, h := range factory() {
			r.Use(h)
		}
	}
}
