package oidc

import (
	"github.com/gin-gonic/gin"
	"github.com/gomooth/utils/valutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/account/internal/helper"
	adminauth "server-api/modules/account/internal/service/admin/auth"
	svc "server-api/modules/account/internal/service/admin/oidc"
	sharedaudit "server-api/shared/audit"
)

// Controller OIDC 统一身份认证域控制器（公开端点 + 管理端身份源维护 + 自助绑定）。
type Controller struct{}

// SECTION: 公开端点（公开组：RESTFul + 仅 IP 级限流，无 JWT 守卫）

// ListPublicProviders 登录页公开身份源摘要（永不返回配置细节）。
func (c *Controller) ListPublicProviders(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	entities, err := new(svc.Service).ListPublicProviders(ctx.Request.Context())
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Retrieve(entities)
}

// AuthorizeLogin 发起 OIDC 登录授权（公开端点）：透传 Origin 头与 Host 供
// 回调地址白名单校验（flow 层职责）。
func (c *Controller) AuthorizeLogin(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.AuthorizeLoginRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}
	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	resp, err := new(svc.Service).AuthorizeLogin(ctx.Request.Context(), uint(valutil.Int(ctx.Param("id"))), &in,
		ctx.GetHeader("Origin"), ctx.Request.Host)
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Post(resp)
}

// Callback 回调统一入口（公开端点，登录与绑定共用）：bind 用途在服务层先
// 鉴权后消费——bindUserResolver 返回预解析的 Bearer 用户（401 不消耗
// state，供前端刷新后重试；归属不符 403 作废）；登录签发选项透传请求环境。
//
// 公开回调没有 guard 链，审计操作者须在此预注入：消费 state 之前解析 Bearer
// （login 流无 Bearer，解析失败忽略即可），成功则以 Actor 注入请求 ctx
// （领域审计事件的缺省操作者来源）、以 Identity 写 gin context（HTTP 级审计
// 采集），resolver 复用缓存值不再二次验签。gin 直传 *gin.Context 当
// ContextWithFallback=false 时 Value/Deadline 恒零值——Actor 与 OTel span
// 全丢，故服务层只收 ctx.Request.Context() 的派生。
func (c *Controller) Callback(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.CallbackRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}
	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	reqCtx := ctx.Request.Context()
	bindUserID := uint(0)
	if user, err := helper.ParseAdminAccessUser(ctx); err == nil && user.GetID() > 0 {
		bindUserID = user.GetID()
		reqCtx = sharedaudit.WithActor(reqCtx, sharedaudit.Actor{
			UserID:  user.ID,
			Account: user.Account,
			IP:      ctx.ClientIP(),
		})
		ctx.Request = ctx.Request.WithContext(reqCtx)
		// HTTP 级审计采集读 gin context 键（形态照 helper/guard.go auditIdentitySetter）
		ctx.Set(sharedaudit.IdentityKey, sharedaudit.Identity{UserID: user.ID, Account: user.Account})
	}

	resp, err := new(svc.Service).HandleCallback(reqCtx, &in, func() (uint, error) {
		if bindUserID > 0 {
			return bindUserID, nil
		}
		return 0, xerror.NewXCode(xcode.Unauthorized, "绑定回调缺少身份凭证")
	},
		adminauth.WithClientIP(ctx.ClientIP()),
		adminauth.WithUserAgent(ctx.Request.UserAgent()),
		adminauth.WithReferer(ctx.Request.Referer()),
	)
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Post(resp)
}

// SECTION: 自助端点（受保护组：当前登录用户本人）

// MyBindings 个人绑定页：启用身份源 × 当前用户绑定状态（含防锁死标志）。
func (c *Controller) MyBindings(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	user := helper.UserFromContext(ctx)
	if user.GetID() == 0 {
		rru.WithError(xerror.NewXCode(xcode.Unauthorized))
		return
	}
	resp, err := new(svc.Service).MyBindings(ctx.Request.Context(), user.GetID())
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Retrieve(resp)
}

// AuthorizeBind 发起当前用户的 OIDC 绑定授权（自助端点）。
func (c *Controller) AuthorizeBind(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	user := helper.UserFromContext(ctx)
	if user.GetID() == 0 {
		rru.WithError(xerror.NewXCode(xcode.Unauthorized))
		return
	}

	var in svc.AuthorizeBindRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}
	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	resp, err := new(svc.Service).AuthorizeBind(ctx.Request.Context(), user.GetID(), &in,
		ctx.GetHeader("Origin"), ctx.Request.Host)
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Post(resp)
}

// UnbindMine 解绑当前用户的指定绑定记录（严格限定本人，含防锁死校验）。
func (c *Controller) UnbindMine(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	user := helper.UserFromContext(ctx)
	if user.GetID() == 0 {
		rru.WithError(xerror.NewXCode(xcode.Unauthorized))
		return
	}
	err := new(svc.Service).UnbindMine(ctx.Request.Context(), user.GetID(), uint(valutil.Int(ctx.Param("id"))))
	rru.Delete(err)
}

// SECTION: 管理端点（受保护组 + RBAC 权限点）

// ListProviders 身份源管理列表（全量倒序，附绑定数与脱敏状态）。
func (c *Controller) ListProviders(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	entities, err := new(svc.Service).ListProviders(ctx.Request.Context())
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Retrieve(entities)
}

// GetProvider 身份源详情（脱敏）。
func (c *Controller) GetProvider(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	entity, err := new(svc.Service).GetProvider(ctx.Request.Context(), uint(valutil.Int(ctx.Param("id"))))
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Retrieve(entity)
}

// CreateProvider 创建身份源（密钥加密落库；响应不回显密钥）。
func (c *Controller) CreateProvider(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.CreateProviderRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}
	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	entity, err := new(svc.Service).CreateProvider(ctx.Request.Context(), &in)
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Post(entity)
}

// ModifyProvider 修改身份源（整体替换；clientSecret 留空保留原密文）。
func (c *Controller) ModifyProvider(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.ModifyProviderRequest
	if err := ctx.ShouldBindJSON(&in); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}
	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	entity, err := new(svc.Service).UpdateProvider(ctx.Request.Context(), uint(valutil.Int(ctx.Param("id"))), &in)
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Post(entity)
}

// DeleteProvider 软删身份源（仍存在未解绑绑定时拒绝）。
func (c *Controller) DeleteProvider(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	err := new(svc.Service).DeleteProvider(ctx.Request.Context(), uint(valutil.Int(ctx.Param("id"))))
	rru.Delete(err)
}

// TestProvider 测试连接（Discovery 探测 + 状态回写）。
func (c *Controller) TestProvider(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	result, err := new(svc.Service).TestProvider(ctx.Request.Context(), uint(valutil.Int(ctx.Param("id"))))
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Post(result)
}

// PaginateProviderBindings 身份源下的绑定分页（绑定管理抽屉）：身份源取路径
// 参数 :id（query 同名字段不采纳——防跨身份源越权查询），与本文件其余 :id
// handler 同口径。
func (c *Controller) PaginateProviderBindings(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	var in svc.PaginateBindingsRequest
	if err := ctx.ShouldBindQuery(&in); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}
	in.ProviderID = uint(valutil.Int(ctx.Param("id")))
	if err := in.Validate(); nil != err {
		rru.WithError(xerror.NewXCode(xcode.RequestParamError, err.Error()))
		return
	}

	records, total, err := new(svc.Service).PaginateProviderBindings(ctx.Request.Context(), &in)
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.ListWithPagination(total, records)
}

// ListUserBindings 指定用户的全部 OIDC 绑定（用户管理页消费）。
func (c *Controller) ListUserBindings(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	entities, err := new(svc.Service).ListUserBindings(ctx.Request.Context(), uint(valutil.Int(ctx.Param("id"))))
	if err != nil {
		rru.WithError(err)
		return
	}
	rru.Retrieve(entities)
}

// AdminUnbind 管理员强制解绑（不受防锁死限制）。
func (c *Controller) AdminUnbind(ctx *gin.Context) {
	rru := helper.NewResponse(ctx, true)

	err := new(svc.Service).AdminUnbind(ctx.Request.Context(), uint(valutil.Int(ctx.Param("id"))))
	rru.Delete(err)
}
