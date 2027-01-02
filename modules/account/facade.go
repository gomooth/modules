package account

import (
	"context"
	"log/slog"

	"github.com/gin-gonic/gin"
	fwmod "github.com/gomooth/framework/module"

	"server-api/internal/config"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/helper"
	mwopenapi "server-api/modules/account/internal/middleware/openapi"
)

// IFacade 跨模块契约（模块唯一对外出口， 红线：model 不跨模块）。
// 契约语义 = 只读查询 + 组合件工厂（组合件无业务状态、
// 错误就地 abort、禁止内联业务逻辑、返回类型不含 gorm model）。
type IFacade interface {
	fwmod.IFacade // 家族封印基座

	// SECTION: 鉴权组合件工厂（跨模块受保护路由开箱即用）

	// UserGuard 用户端链：受保护标记+RESTFul+JWT(单端,DB10)+RoleUser+审计身份+HTTP缓存(按配置)
	UserGuard() []gin.HandlerFunc

	// AdminGuard 管理端链：受保护标记+RESTFul+JWT(多地,DB11)+角色段(默认 RoleSuper，可经 registry 注入反转)+审计身份+HTTP缓存(按配置)
	AdminGuard() []gin.HandlerFunc

	// OpenapiAuth 开放面完整链：受保护标记+SignDebug+AppID+时间窗+状态+签名+HTTP缓存(按配置)
	OpenapiAuth() []gin.HandlerFunc

	// OpenapiAuthWithoutSign 开放面轻链：受保护标记+SignDebug+AppID+状态（凭证类端点）
	OpenapiAuthWithoutSign() []gin.HandlerFunc

	// ParseOpenAPP 上下文解析三方应用（剥密钥）
	ParseOpenAPP(ctx context.Context) (OpenAPPBrief, error)

	// NOTE: 新增跨模块只读出口加在此处之前

	// UserBriefs 按 ID 批量取用户简要信息。
	UserBriefs(ctx context.Context, ids ...int64) ([]UserBrief, error)

	// HasAnyRole 判断用户是否持有任一角色（角色名为 "user"/"super"）
	HasAnyRole(ctx context.Context, userID int64, roles ...string) (bool, error)

	// RoleName 角色字符串（"user"/"super"）
	RoleName(genre uint8) string
}

// Facade 模块唯一对外能力入口（零业务状态；测试替身唯一可换点，仅测试可赋值）。
var Facade IFacade = &facade{}

// facade 私有实现（嵌入家族基座；返回类型不得携带 gorm model）。
type facade struct{ fwmod.Facade }

// dbName 模块使用的数据库连接名（[modules.account].db_connect，默认 platform）。
func dbName() string {
	return config.Current().ModuleDBConnect("account")
}

// 角色常量与解析：权威定义在 internal/attr/role.go，此处为跨模块只读出口。
const (
	RoleUser  = attr.RoleUser  // 用户
	RoleSuper = attr.RoleSuper // 超级管理员
)

// UserBrief 用户简要信息（跨模块只读消费的唯一形态， 红线：model 不跨模块）。
type UserBrief struct {
	ID       int64
	Account  string
	Nickname string
	Email    string
	State    int8 // 账号状态原值（1 有效，其余取值见 model.User.StateText），消费方按它过滤停用账号
	Roles    []string
}

// UserBriefs 按 ID 批量取用户简要信息。
func (f *facade) UserBriefs(ctx context.Context, ids ...int64) ([]UserBrief, error) {
	if len(ids) == 0 {
		return nil, nil
	}

	uids := make([]uint, 0, len(ids))
	for _, id := range ids {
		uids = append(uids, uint(id))
	}

	users, err := dao.BriefUsers(ctx, uids)
	if err != nil {
		return nil, err
	}

	out := make([]UserBrief, 0, len(users))
	for _, u := range users {
		roles := make([]string, 0, len(u.UserRoles))
		for _, r := range u.UserRoles {
			roles = append(roles, f.RoleName(r.Genre))
		}
		out = append(out, UserBrief{
			ID:       int64(u.ID),
			Account:  u.Account,
			Nickname: u.Nickname,
			Email:    u.Email,
			State:    u.State,
			Roles:    roles,
		})
	}
	return out, nil
}

// HasAnyRole 判断用户是否持有任一角色（角色名为 "user"/"super"）。
// 未知角色名按无匹配处理（fail-secure：不折叠为 user——曾把任意名字折叠
// 成 RoleUser，调用方问「有无 editor 角色」实答「有无 user 角色」的
// fail-open 陷阱；跨模块消费方传自定义角色名时语义反转，行为变更）。
func (f *facade) HasAnyRole(ctx context.Context, userID int64, roles ...string) (bool, error) {
	genres := make([]uint8, 0, len(roles))
	for _, r := range roles {
		switch r {
		case "super":
			genres = append(genres, uint8(attr.RoleSuper))
		case "user":
			genres = append(genres, uint8(attr.RoleUser))
		default:
			slog.WarnContext(ctx, "HasAnyRole: unknown role name treated as no-match", "role", r)
		}
	}
	if len(genres) == 0 {
		return false, nil
	}

	return dao.UserHasGenre(ctx, uint(userID), genres)
}

// RoleName 角色字符串（"user"/"super"）。
func (f *facade) RoleName(genre uint8) string {
	if attr.Role(genre) == attr.RoleSuper {
		return "super"
	}
	return "user"
}

// OpenAPPBrief 三方应用简要信息（AppSecret 永不出模块——红线同源）。
type OpenAPPBrief struct {
	AppID string
	State int8 // attr.OpenAPPState 值域（含负值态 Forbidden/Stopped）
}

// UserGuard 用户端受保护组中间件链（组合单点在 helper——单实现双出口）。
func (f *facade) UserGuard() []gin.HandlerFunc { return helper.UserGuard() }

// AdminGuard 管理端受保护组中间件链（组合单点在 helper）。
func (f *facade) AdminGuard() []gin.HandlerFunc { return helper.AdminGuard() }

// OpenapiAuth 开放面完整鉴权链（组合单点在 middleware/openapi.Guard）。
func (f *facade) OpenapiAuth() []gin.HandlerFunc { return mwopenapi.Guard() }

// OpenapiAuthWithoutSign 开放面轻鉴权链（仅 AppID+状态）。
func (f *facade) OpenapiAuthWithoutSign() []gin.HandlerFunc { return mwopenapi.GuardWithoutSign() }

// ParseOpenAPP 从上下文解析三方应用简要信息（经 OpenapiAuth 链写入；
// 无值返回零值+nil，对齐 helper.ParseOpenAPP 既有语义）。
func (f *facade) ParseOpenAPP(ctx context.Context) (OpenAPPBrief, error) {
	app, err := helper.ParseOpenAPP(ctx)
	if err != nil || app == nil {
		return OpenAPPBrief{}, err
	}
	return OpenAPPBrief{AppID: app.AppID, State: int8(app.State)}, nil
}
