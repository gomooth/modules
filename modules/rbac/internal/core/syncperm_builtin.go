package core

import (
	"strings"

	"server-api/internal/registry"
)

// 内置缺省过滤（恒生效、不可关闭；与宿主 RegisterRouteFilter 登记位叠加，
// 宿主只需登记业务专属的排除）。按剥离端口段后的路径判定（AdminAPIPath
// 同款剥离），目录 / 域名隔离两形态同义。
var (
	// builtinExcludedPaths 精确表：平台探活与静态资源、account 匿名面、
	// 本模块本人 profile
	builtinExcludedPaths = map[string]struct{}{
		"/endpoint":                             {}, // 平台探活（router.Any 九方法）
		"/healthz":                              {}, // 平台探活
		"/readyz":                               {}, // 平台探活
		"/storage/*filepath":                    {}, // 静态资源
		"/account/oidc/callback":                {}, // OIDC 登录回调（匿名）
		"/account/oidc/providers/public":        {}, // OIDC 身份源摘要（匿名）
		"/account/oidc/providers/:id/authorize": {}, // OIDC 发起授权（匿名）
		"/rbac/profile":                         {}, // 本人 profile（权限件内置放行、未走登记位）
	}
	// builtinExcludedPrefixes 前缀表：account 认证域——登录 / 刷新（匿名）与
	// 登出 / 改密（本人凭据操作）
	builtinExcludedPrefixes = []string{"/account/auth/"}
)

// builtinExcluded 内置层判定：入参为剥离端口段后的 API 路径。命中 = 平台探活
// （精确表或模块探活形态）或静态资源或 account 匿名面或本人 profile。
func builtinExcluded(apiPath string) bool {
	if _, hit := builtinExcludedPaths[apiPath]; hit {
		return true
	}
	if strings.HasSuffix(apiPath, "/ping") && isProbePing(apiPath) {
		return true
	}
	for _, prefix := range builtinExcludedPrefixes {
		if strings.HasPrefix(apiPath, prefix) {
			return true
		}
	}
	return false
}

// isProbePing 模块探活形态判定：/ping 本体或「单段静态模块段 + /ping」
// （/notify/ping、/rbac/ping）。深层（/a/b/ping）与带参（/:id/ping）的 *ping
// 是业务连通性测试路由，不是探活——内置层恒生效，误吞会把业务权限点连同
// 绑定一并退役且无出口（重命名路由除外）。
func isProbePing(apiPath string) bool {
	rest := strings.TrimSuffix(apiPath, "/ping")
	if rest == "" {
		return true // /ping 本体（已在精确表，此处兜底）
	}
	seg := strings.TrimPrefix(rest, "/")
	return seg != "" && !strings.Contains(seg, "/") && !strings.Contains(seg, ":")
}

// routeKey 自助路由放行键（method + 完整路由模板，与权限件同款精确相等）。
type routeKey struct {
	method string
	path   string
}

// selfServiceKeys 管理端本人自助路由登记项的放行键集（挂载期登记的读取侧——
// 须在路由挂载后调用：cmd 形态下同步命令的挂载闭包执行前登记表为空）。键按
// 剥离端口段后的路径归一：隔离开关换形态后，另一形态字面量的存量行同样命中
// 退役候选，不逃逸成永久可授予行。
func selfServiceKeys() map[routeKey]struct{} {
	keys := make(map[routeKey]struct{})
	for _, r := range registry.SelfServiceRoutes(registry.PortAdmin) {
		keys[routeKey{method: r.Method, path: AdminAPIPath(r.Path)}] = struct{}{}
	}
	return keys
}

// syncRouteFilter 组合判定闭包：内置缺省层 ∪ 管理端自助路由登记项 ∪ 宿主层
// （host 可 nil）。自助登记项在挂载期注入，故组合闭包须在路由挂载后构建；
// 注册形态路由（含端口段）统一剥离后与内置表、自助键判定（目录 / 域名隔离
// 两形态同义），宿主层按注册形态原样判定。
func syncRouteFilter(host RouteFilter) RouteFilter {
	ssKeys := selfServiceKeys()
	return func(method, path string) bool {
		stripped := AdminAPIPath(path)
		if builtinExcluded(stripped) {
			return true
		}
		if _, hit := ssKeys[routeKey{method: method, path: stripped}]; hit {
			return true
		}
		return host != nil && host(method, path)
	}
}
