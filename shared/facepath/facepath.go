// Package facepath 模块面路由前缀助手：URL 约定 [<端口段>/]<模块段> 的唯一
// 实现（account 面壳与 mooth 生成面壳共用，杜绝字面前缀分叉）。
//
// 约定：
//   - 模块段恒存在——模块命名空间是归属与防撞边界（域名模式下多模块共享
//     域名，模块段是唯一分隔）
//   - 端口段 iff 目录隔离：isolation="path"（同域名，网关按 /admin /user
//     /openapi 前缀路由三端口）；isolation="domain"（独立域名，Host 路由）
//     无端口段
//   - 缺省：admin/user = path、openapi = domain（端口登记表在
//     internal/config——新增端口在登记表加一行，本包自动可用）
//   - 求值时机 = 路由挂载闭包期（配置解析后：模块清单装配先于配置解析，
//     Register 期 config.Current() 为零值不可读）。isolation 不参与热重载
//     （路由挂载一次性），改后需重启
package facepath

import (
	"fmt"
	"strings"

	"server-api/internal/config"
)

// Prefix 返回 port 端口下 module 模块的路由前缀（含模块段）：
// 目录隔离 "/admin/audit"；域名隔离 "/audit"。
// 未知端口名 panic（挂载期即启动期，fail-fast：生成器笔误立即炸出；
// 合法清单由 config.IsolationPorts 动态生成，免手工维护）。
// 隔离模式取值合法性由 config.validate 启动期把关（仅 ""/path/domain）。
func Prefix(port, module string) string {
	isolation, ok := config.ServerIsolation(config.Current(), port)
	if !ok {
		panic(fmt.Sprintf("facepath: 未知端口 %q（合法：%s）", port, strings.Join(config.IsolationPorts(), "/")))
	}
	if isolation == "domain" {
		return "/" + module
	}
	return "/" + port + "/" + module
}
