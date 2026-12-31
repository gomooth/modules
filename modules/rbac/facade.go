package rbac

import (
	"context"

	fwmod "github.com/gomooth/framework/module"

	"server-api/modules/rbac/internal/core"
	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/middleware"
)

// 对其他模块的只读服务契约（模块唯一对外出口， 红线）：
// 其他模块只准 import 本模块根包；Facade 返回类型不得携带 gorm model。

// IFacade 跨模块只读契约：嵌入 fwmod.IFacade 家族封印基座；新增出口加在 NOTE 锚之前。
type IFacade interface {
	fwmod.IFacade

	// HasPermission 判定用户对 method+path 的授权（super 短路+权限集
	// 匹配——校验件同款语义的跨模块只读出口）。
	HasPermission(ctx context.Context, userID int64, method, path string) (bool, error)
	// RolesOfUser 用户持有的启用角色（跨模块显示用：无 gorm model）。
	RolesOfUser(ctx context.Context, userID int64) ([]RoleBrief, error)
	// ScopeOf 用户数据权限（策略+部门 id 集——业务 dao 显式接入范式）。
	ScopeOf(ctx context.Context, userID int64) (ScopeBrief, error)
	// UsersWithPermission 按权限点反查持有用户 id（启用权限点的「启用角色路径 ∪
	// 账号直授」持有者并集，去重升序；super 不经权限点绑定放权，不在结果里）。
	// path 为权限点注册形态（路由字面量，含 ":param" 段；目录/域名隔离两形态
	// 同义）——精确匹配，不做参数段与通配尾缀展开，与 HasPermission 吃请求 path
	// 的通配判定不对称；无启用点命中返回空集（非 nil）。
	UsersWithPermission(ctx context.Context, method, path string) ([]uint, error)

	// NOTE: 新增跨模块只读出口加在此处之前
}

// Facade 模块对外唯一能力入口（零业务状态；测试替身唯一可换点，仅测试可赋值）。
var Facade IFacade = &facade{}

// facade 私有实现（嵌入家族基座）。
type facade struct{ fwmod.Facade }

// ScopeBrief 数据权限简要（跨模块只读——无 gorm model）。
type ScopeBrief struct {
	IsSuper  bool
	Strategy uint8
	DeptIDs  []uint
}

// RoleBrief 角色简要（跨模块只读消费的唯一形态）。
type RoleBrief struct {
	ID    uint
	Title string
	State int8
}

// HasPermission 转调校验件能力（super 短路+权限集匹配；不含 strict
// 未登记路由语义——跨模块查询语义恒为「命中与否」）。
func (f *facade) HasPermission(ctx context.Context, userID int64, method, path string) (bool, error) {
	return middleware.HasPermission(ctx, uint(userID), method, path)
}

// ScopeOf 转调 core（跨模块出口形态）。
func (f *facade) ScopeOf(ctx context.Context, userID int64) (ScopeBrief, error) {
	sc, err := core.ScopeOf(ctx, uint(userID))
	if err != nil {
		return ScopeBrief{}, err
	}
	return ScopeBrief{IsSuper: sc.IsSuper, Strategy: uint8(sc.Strategy), DeptIDs: sc.DeptIDs}, nil
}

// RolesOfUser 用户启用角色列表。
func (f *facade) RolesOfUser(ctx context.Context, userID int64) ([]RoleBrief, error) {
	roles, err := dao.NewRole().RolesOfUser(ctx, uint(userID))
	if err != nil {
		return nil, err
	}
	out := make([]RoleBrief, 0, len(roles))
	for _, r := range roles {
		out = append(out, RoleBrief{ID: r.ID, Title: r.Title, State: r.State})
	}
	return out, nil
}

// UsersWithPermission 按权限点反查持有用户 id（转调 dao 的两路并集查询）。
func (f *facade) UsersWithPermission(ctx context.Context, method, path string) ([]uint, error) {
	return dao.NewPermission().UserIDsOfPermission(ctx, method, path)
}

// RegisterMenuResolver 宿主登记权限点归属菜单解析器（单值，后登记覆盖；nil=
// 注销）：同步建行与管理端启动补解析共用同一解析器。入参为剥离端口段的
// API 路径，返回菜单路径与是否命中。映射表属宿主，市场不内置。
func RegisterMenuResolver(r core.MenuResolver) {
	core.SetMenuResolver(r)
}

// RegisterTitleResolver 宿主登记权限点标题解析器（可多个，按登记序首个命中）：
// 同步建行与既有行标题回填共用；入参为（HTTP 方法, 注册形态 path），返回显示
// 标题与是否命中。标题表属宿主，市场不内置（缺省标题恒为「METHOD PATH」
// 语言中立形态；手工定制过的标题绝不覆盖）。
func RegisterTitleResolver(r core.TitleResolver) {
	core.AddTitleResolver(r)
}

// RegisterRouteFilter 宿主登记权限点路由过滤器（可多个，任一命中即排除）：
// 入参为（HTTP 方法, 注册形态 path——目录隔离形态含端口段），返回 true 表示
// 该路由不是权限点。过滤表属宿主，市场不内置：框架探活（/healthz、/ping、
// /ping 结尾的模块探活）、匿名/本人自助路由（登录/登出/改密、收件箱等）与
// 静态资源根本不该进授权树。同步跳过建行，存量行退役（清角色绑定与用户直授、
// 解引用页面入口、软删——统计 retired）。装配期登记，未登记零开销。
func RegisterRouteFilter(r core.RouteFilter) {
	core.AddRouteFilter(r)
}
