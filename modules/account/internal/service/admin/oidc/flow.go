// flow.go OIDC 授权发起与回调状态机：
//   - 发起（login/bind 共用校验链）：身份源存在且启用 → redirect_uri 白名单
//     （固定优先，动态限本站回调路径）→ PKCE+state+nonce 写 Redis → 授权地址；
//   - 回调：state 探查 → bind 用途先鉴权（401 不消耗 / CSRF 作废）→ GETDEL
//     原子消费 → 换票验签 → 账号解析状态机（绑定→自动匹配→自动建号）→ 签发。
//
// 错误语义：401 仅出现在 bind 用途 Bearer 无效（前端刷新重试依据）；403 为
// CSRF 或资格类拒绝；Redis 故障恒 11011；换票失败恒 11033（502 网关语义）。

package oidc

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gomooth/framework/dberror"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"golang.org/x/oauth2"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/secrets"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/model"
	oidc "server-api/modules/account/internal/oidc"
	authsvc "server-api/modules/account/internal/service/auth"
	"server-api/shared/ecode"
)

// 绑定回调分支的审计动作（objectType 复用 objTypeBind）。
const (
	actionBindCreate         = "oidc_bind.create"           // 已登录用户主动绑定
	actionBindAutoBind       = "oidc_bind.auto_bind"        // 按账号名自动关联既有账号
	actionBindCreateUserBind = "oidc_bind.create_user_bind" // 自动建号并绑定
)

// oidcCallbackPath 动态 redirect_uri 的唯一合法路径（精确相等）。
const oidcCallbackPath = "/auth/oidc/callback"

// beforeCreateUserBindHook 自动建号事务提交前的测试注入缝（生产恒 nil，
// 严禁非测试代码赋值）：并发首登竞态用例在此窗口制造对手写入（另一请求
// 已完成建号+绑定），使本路 INSERT 撞真实 uk_oidc_binds_provider_subject
// 唯一索引、走回滚+复查自愈分支——与 ClientFactory 同族的测试缝。
var beforeCreateUserBindHook func(ctx context.Context)

// SECTION: 发起授权

// AuthorizeLogin 发起 OIDC 登录授权（公开接口）：校验身份源可用与回调地址
// 白名单后，生成一次性 state 写 Redis 并返回浏览器跳转地址。reqOrigin/reqHost
// 为当前请求的 Origin 头与 Host（可为空串——Origin 空仅按 Host 规则校验）。
func (s *Service) AuthorizeLogin(ctx context.Context, providerID uint, in *AuthorizeLoginRequest, reqOrigin, reqHost string) (*AuthorizeResponse, error) {
	provider, redirectURI, err := authorizePreflight(ctx, providerID, in.RedirectURI, reqOrigin, reqHost)
	if err != nil {
		return nil, err
	}

	authorizeURL, _, err := buildAuthorize(ctx, provider, redirectURI, purposeLogin, 0)
	if err != nil {
		return nil, err
	}
	return &AuthorizeResponse{AuthorizeURL: authorizeURL}, nil
}

// AuthorizeBind 发起当前用户的 OIDC 绑定授权（自助接口）：同登录校验链 +
// 已绑定拦截，state 载荷携带 bindUserId 供回调归属校验（Bind CSRF 防线）。
func (s *Service) AuthorizeBind(ctx context.Context, userID uint, in *AuthorizeBindRequest, reqOrigin, reqHost string) (*AuthorizeResponse, error) {
	provider, redirectURI, err := authorizePreflight(ctx, in.ProviderID, in.RedirectURI, reqOrigin, reqHost)
	if err != nil {
		return nil, err
	}

	// 已绑定该身份源（任意外部账号）直接拒绝：绑定入口只对未绑定用户开放
	if _, err := dao.NewOIDCAccountBind().FirstByProviderUser(ctx, provider.ID, userID); err == nil {
		return nil, xerror.NewXCode(moecode.OIDCAlreadyBound)
	} else if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
		return nil, err
	}

	authorizeURL, _, err := buildAuthorize(ctx, provider, redirectURI, purposeBind, userID)
	if err != nil {
		return nil, err
	}
	return &AuthorizeResponse{AuthorizeURL: authorizeURL}, nil
}

// authorizePreflight 发起授权公共前置：身份源存在（11021）、启用（11022）、
// redirect_uri 白名单（400）。
func authorizePreflight(ctx context.Context, providerID uint, frontendURI, reqOrigin, reqHost string) (*model.OIDCProvider, string, error) {
	provider, err := firstProvider(ctx, providerID)
	if err != nil {
		return nil, "", err
	}
	if !provider.Enabled {
		return nil, "", xerror.NewXCode(moecode.OIDCProviderDisabled)
	}
	redirectURI, err := resolveRedirectURI(provider, frontendURI, reqOrigin, reqHost)
	if err != nil {
		return nil, "", err
	}
	return provider, redirectURI, nil
}

// buildAuthorize 构造授权地址：生成 state/nonce/PKCE verifier（S256 挑战），
// 先取授权地址（含 Discovery，失败不留孤儿状态）再落 Redis。
func buildAuthorize(ctx context.Context, provider *model.OIDCProvider, redirectURI, purpose string, bindUserID uint) (string, string, error) {
	state, nonce, verifier := randomToken(), randomToken(), oauth2.GenerateVerifier()

	authorizeURL, err := ClientFactory().BuildAuthorizeURL(ctx,
		protocolConfig(provider, ""), redirectURI, state, nonce, oauth2.S256ChallengeFromVerifier(verifier))
	if err != nil {
		// 对外通用文案（公开端点不拼探测细节，防无凭证探测 Discovery 配置）；
		// 原因留 Warn 日志供排障
		slog.WarnContext(ctx, "oidc: 构造授权地址失败", "provider_id", provider.ID, "err", err)
		return "", "", xerror.NewXCode(moecode.OIDCExchangeFailed)
	}

	payload := &statePayload{
		Purpose:      purpose,
		ProviderID:   provider.ID,
		RedirectURI:  redirectURI,
		CodeVerifier: verifier,
		Nonce:        nonce,
		BindUserID:   bindUserID,
		CreatedAt:    time.Now(),
	}
	if err := SaveState(ctx, state, payload); err != nil {
		return "", "", err
	}
	return authorizeURL, state, nil
}

// resolveRedirectURI 回调地址白名单（防开放重定向与 code 劫持）：
//   - 身份源配置了固定 redirect_uri：直接采用；前端传值必须全等（否则 400）；
//   - 动态模式：http/https、无 userinfo/fragment/query、路径精确 /auth/oidc/
//     callback，且 redirOrigin 与请求 Origin 同站（Origin 空则跳过该项），
//     并命中 [server.admin.cors].origins 白名单（config.OriginMatcher）或与
//     请求 Host 同主机（反代终结 HTTPS 后透传 $http_host 且同源不配 CORS）。
//
// 回调换票只用 Redis state 保存值，不信任回调请求重传。
func resolveRedirectURI(provider *model.OIDCProvider, frontendURI, reqOrigin, reqHost string) (string, error) {
	badRedirect := func(reason string) (string, error) {
		return "", xerror.NewXCode(ecode.ErrorBadRequest, reason)
	}
	// 首尾空白不进 state（落 Redis 的回调地址恒为裁剪后形态）
	frontendURI = strings.TrimSpace(frontendURI)

	if fixed := strings.TrimSpace(provider.RedirectURI); fixed != "" {
		if frontendURI != "" && frontendURI != fixed {
			return badRedirect("回调地址与身份源配置的固定回调地址不一致")
		}
		return fixed, nil
	}

	u, err := url.Parse(frontendURI)
	if err != nil {
		return badRedirect("回调地址不合法")
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return badRedirect("回调地址须为 http/https 绝对地址")
	}
	if u.User != nil {
		return badRedirect("回调地址不允许携带用户信息")
	}
	if u.RawQuery != "" {
		return badRedirect("回调地址不允许携带 query")
	}
	if u.Fragment != "" || u.RawFragment != "" {
		return badRedirect("回调地址不允许携带 fragment")
	}
	// RawPath 非空=路径含转义编码（/auth/oidc/%63allback 形态），不视作精确相等
	if u.Path != oidcCallbackPath || u.RawPath != "" {
		return badRedirect("回调地址路径须为 " + oidcCallbackPath)
	}

	redirOrigin := u.Scheme + "://" + u.Host
	if reqOrigin != "" && redirOrigin != reqOrigin {
		return badRedirect("回调地址与请求站点不一致")
	}
	if !config.OriginMatcher(global.Config().Server.Admin.CORS.Origins)(redirOrigin) &&
		!strings.EqualFold(u.Host, reqHost) {
		return badRedirect("回调地址不在允许的站点白名单内")
	}
	return frontendURI, nil
}

// SECTION: 回调换票

// HandleCallback OIDC 回调统一入口（登录与绑定共用）：bind 用途先鉴权后消费
// （401 不消耗 state 供前端刷新重试；归属不符作废 state 报 11035），login 用途
// 直接原子消费（公开登录无鉴权可用）。bindUserResolver 注入当前请求的 Bearer
// 解析（controller 层包 gin ctx；服务层保持纯 context.Context 易单测）——返回
// 错误即 401 语义，原样上抛且不消耗 state。
// opts 为登录签发选项（authsvc.LoginOption；控制器用 WithClientIP/WithUserAgent
// 构造后透传即可）。
func (s *Service) HandleCallback(ctx context.Context, in *CallbackRequest, bindUserResolver func() (uint, error), opts ...authsvc.LoginOption) (*CallbackResponse, error) {
	// 1. 探查 state（不删）：bind 用途须先过鉴权与归属校验
	payload, err := GetState(ctx, in.State)
	if err != nil {
		return nil, err
	}
	if payload == nil {
		return nil, xerror.NewXCode(moecode.OIDCStateInvalid)
	}

	bindUserID := uint(0)
	if payload.Purpose == purposeBind {
		// Token 缺失/过期：401 且不消耗 state（前端刷新令牌后重试仍可成功）
		if bindUserResolver == nil {
			return nil, xerror.NewXCode(xcode.Unauthorized, "绑定回调缺少身份凭证")
		}
		userID, rerr := bindUserResolver()
		if rerr != nil {
			return nil, rerr
		}
		// 归属不符（Bind CSRF）：作废 state 并 403——绝不返回 401，避免触发
		// 无辜用户的令牌刷新或强退
		if userID != payload.BindUserID {
			if derr := DeleteState(ctx, in.State); derr != nil {
				return nil, derr
			}
			return nil, xerror.NewXCode(moecode.OIDCStateUserMismatch)
		}
		bindUserID = userID
	}

	// 2. 原子消费（GETDEL）：并发重放恰一路成功，其余折 11032
	consumed, err := ConsumeState(ctx, in.State)
	if err != nil {
		return nil, err
	}
	if consumed == nil {
		return nil, xerror.NewXCode(moecode.OIDCStateInvalid)
	}

	// 3. 身份源发起后仍须存在且启用
	provider, err := firstProvider(ctx, consumed.ProviderID)
	if err != nil {
		return nil, err
	}
	if !provider.Enabled {
		return nil, xerror.NewXCode(moecode.OIDCProviderDisabled)
	}

	// 4. 换票 + id_token 验签（PKCE verifier/nonce 取自 state，redirect_uri
	// 只认发起时保存值）
	clientSecret, err := decryptProviderSecret(ctx, provider)
	if err != nil {
		return nil, err
	}
	identity, err := ClientFactory().ExchangeAndVerify(ctx,
		protocolConfig(provider, clientSecret), consumed.RedirectURI,
		in.Code, consumed.CodeVerifier, consumed.Nonce)
	if err != nil {
		// 对外通用文案（公开端点不拼 IdP 错误细节）；原因留 Warn 日志供排障
		slog.WarnContext(ctx, "oidc: 回调换票失败", "provider_id", provider.ID, "err", err)
		return nil, xerror.NewXCode(moecode.OIDCExchangeFailed)
	}
	if identity == nil || identity.Subject == "" {
		return nil, xerror.NewXCode(moecode.OIDCExchangeFailed, "身份源未返回有效主体标识")
	}

	// 5. 按用途分流
	if consumed.Purpose == purposeBind {
		return s.finishBind(ctx, provider, identity, bindUserID)
	}
	return s.finishLogin(ctx, provider, identity, opts...)
}

// decryptProviderSecret 取换票用 Client Secret 明文：未配置（Public Client）
// 直接透传空串；密文解密失败属数据层故障（密钥轮换/密文损坏）——500 族，
// 与 IdP 无关，不折 11033。
func decryptProviderSecret(ctx context.Context, provider *model.OIDCProvider) (string, error) {
	if provider.ClientSecret == "" {
		return "", nil
	}
	plaintext, err := secrets.Decrypt(provider.ClientSecret)
	if err != nil {
		if errors.Is(err, secrets.ErrNotConfigured) || !secrets.Configured() {
			return "", xerror.NewXCode(moecode.OIDCSecretKeyNotConfigured)
		}
		slog.ErrorContext(ctx, "oidc: 解密身份源密钥失败", "provider_id", provider.ID, "err", err)
		return "", xerror.NewXCode(ecode.ErrorSavedData, "身份源凭证读取失败")
	}
	return plaintext, nil
}

// SECTION: 绑定分支（purpose = bind）

// finishBind 完成已登录用户的主动绑定：双向唯一性校验（同一 sub 已被绑定 /
// 当前用户已绑定该身份源均 11025）后落绑定行并发审计。
func (s *Service) finishBind(ctx context.Context, provider *model.OIDCProvider, identity *oidc.Identity, bindUserID uint) (*CallbackResponse, error) {
	binds := dao.NewOIDCAccountBind()

	// 同一外部身份（provider, sub）已被绑定（含本人重复绑定同一 sub）
	if _, err := binds.FirstByProviderSubject(ctx, provider.ID, identity.Subject); err == nil {
		return nil, xerror.NewXCode(moecode.OIDCAlreadyBound)
	} else if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
		return nil, err
	}
	// 当前用户在该身份源下已有其他外部账号
	if _, err := binds.FirstByProviderUser(ctx, provider.ID, bindUserID); err == nil {
		return nil, xerror.NewXCode(moecode.OIDCAlreadyBound)
	} else if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
		return nil, err
	}

	bind := bindSnapshot(provider.ID, bindUserID, identity)
	if err := binds.Create(ctx, bind); err != nil {
		if dberror.IsDuplicateEntry(err) {
			// 先查后写仍有并发窗口：另一请求抢先把该身份绑走
			return nil, xerror.NewXCode(moecode.OIDCAlreadyBound)
		}
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	emitAudit(ctx, objTypeBind, bind.ID, actionBindCreate, nil, toBindingEntity(bind))
	return &CallbackResponse{Mode: ModeBind, Binding: toBindingEntity(bind)}, nil
}

// SECTION: 登录分支（purpose = login，账号解析状态机）

// finishLogin 账号解析固定顺序：既有绑定 → 按账号名自动匹配（可选）→
// 自动建号（可选）→ 都不命中拒 11026。
func (s *Service) finishLogin(ctx context.Context, provider *model.OIDCProvider, identity *oidc.Identity, opts ...authsvc.LoginOption) (*CallbackResponse, error) {
	binds := dao.NewOIDCAccountBind()

	// 1. 既有绑定命中 → 快照刷新 + 签发
	bind, err := binds.FirstByProviderSubject(ctx, provider.ID, identity.Subject)
	switch {
	case err == nil:
		return s.loginViaBind(ctx, bind, identity, opts...)
	case !xerror.IsXCode(err, xcode.DBRecordNotFound):
		return nil, err
	}

	// 2. 按账号名自动匹配（仅 auto_bind_by_account 开启；候选值非空且 ≤32 才查）
	if provider.AutoBindByAccount {
		if user, bind, ok, err := s.autoBindByAccount(ctx, provider, identity); err != nil {
			return nil, err
		} else if ok {
			resp, err := s.issueLoginForBind(ctx, bind, user, identity, opts...)
			if err != nil {
				return nil, err
			}
			// 自动匹配进的既有账号同样回填空邮箱（与既有绑定路径同口径，
			// 签发成功之后——资格闸拒绝的登录不写资料）
			s.backfillEmailIfEmpty(ctx, user.ID, identity.Email)
			return resp, nil
		}
	}

	// 3. 自动建号（仅 auto_create_user 开启）
	if provider.ShouldAutoCreateUser() {
		return s.autoCreateAndLogin(ctx, provider, identity, opts...)
	}

	// 4. 未命中且不允许建号
	return nil, xerror.NewXCode(moecode.OIDCUserNotBound)
}

// autoBindByAccount 按 account_claim 匹配既有本地账号：命中并创建绑定后返回
// 用户与绑定行（ok=true）；未命中返回 (nil, nil, false, nil) 交由后续分支。
func (s *Service) autoBindByAccount(ctx context.Context, provider *model.OIDCProvider, identity *oidc.Identity) (*model.VWUser, *model.OIDCAccountBind, bool, error) {
	candidate := accountClaimValue(provider.AccountClaim, identity)
	if candidate == "" || utf8.RuneCountInString(candidate) > 32 {
		return nil, nil, false, nil
	}

	user, err := dao.NewVWUser().FirstByAccount(ctx, candidate, "UserRoles")
	if err != nil {
		if xerror.IsXCode(err, xcode.DBRecordNotFound) {
			return nil, nil, false, nil
		}
		return nil, nil, false, err
	}

	// 防超管接管：id==1 / account 侧 RoleSuper / RBAC super
	// 三者任一命中即拒绝；IsSuper 查库失败 fail-secure 同罚 11030
	if err := ensureNotSuper(ctx, user); err != nil {
		return nil, nil, false, err
	}

	// 该用户已绑定当前身份源的其他 sub
	binds := dao.NewOIDCAccountBind()
	if _, err := binds.FirstByProviderUser(ctx, provider.ID, user.ID); err == nil {
		return nil, nil, false, xerror.NewXCode(moecode.OIDCAlreadyBound)
	} else if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
		return nil, nil, false, err
	}

	bind := bindSnapshot(provider.ID, user.ID, identity)
	if err := binds.Create(ctx, bind); err != nil {
		if dberror.IsDuplicateEntry(err) {
			// 并发窗口：同 sub 已被抢绑/该用户刚绑了此身份源
			return nil, nil, false, xerror.NewXCode(moecode.OIDCAlreadyBound)
		}
		return nil, nil, false, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}
	emitAudit(ctx, objTypeBind, bind.ID, actionBindAutoBind, nil, toBindingEntity(bind))
	return user, bind, true, nil
}

// autoCreateAndLogin 自动建号并登录：账号/昵称/头像按
// account_gen 规则生成，users+user_stats+user_roles+oidc_account_binds 单事务
// 原子落库；并发首登撞唯一索引时回滚（无孤儿行）并复查既有绑定自愈。
func (s *Service) autoCreateAndLogin(ctx context.Context, provider *model.OIDCProvider, identity *oidc.Identity, opts ...authsvc.LoginOption) (*CallbackResponse, error) {
	// 账号名候选的 claim 种子：email claim 取 @ 前局部——
	// 与自动匹配（用全 email 比对 users.account）消费口径不同，不可复用原值
	claimVal := accountClaimValue(provider.AccountClaim, identity)
	if provider.AccountClaim == "email" {
		claimVal = emailLocalPart(claimVal)
	}
	account, err := generateUniqueAccount(ctx,
		claimVal,
		identity.PreferredUsername, identity.Email, identity.Subject)
	if err != nil {
		return nil, err
	}

	user := &model.User{
		Account:      account,
		Nickname:     truncateRunes(cmpOr(identity.Name, identity.PreferredUsername, account), nicknameMaxLen),
		Email:        truncateRunes(strings.TrimSpace(identity.Email), bindEmailMaxLen),
		AvatarURL:    safeAvatarURL(identity.Picture),
		Password:     "", // OIDC 托管账号无本地密码（改密 11031 引导走 IdP）
		State:        1,
		CheckedGenre: uint8(attr.RoleUser),
	}
	stat := &model.UserStat{FromPlatformID: attr.UserFromPlatformOIDC}
	bind := bindSnapshot(provider.ID, 0, identity)

	// 测试缝（生产恒 nil）：并发首登竞态用例在唯一性预查与建号事务之间
	// 制造对手写入
	if beforeCreateUserBindHook != nil {
		beforeCreateUserBindHook(ctx)
	}

	if err := dao.NewOIDCAccountBind().CreateUserAndBind(ctx, user, stat, []int8{int8(attr.RoleUser)}, bind); err != nil {
		if dberror.IsDuplicateEntry(err) {
			// 并发首登自愈：另一请求已完成建号+绑定，
			// 本路整事务回滚（无孤儿用户行）→ 复查既有绑定走登录。撞点：
			// 事务内 users 插入先行于绑定插入，通常先撞 users.account 唯一
			// 索引（基名同被占）；败者若已生成带后缀账号则撞
			// uk_oidc_binds_provider_subject——两者同折 dberror.IsDuplicateEntry
			slog.InfoContext(ctx, "oidc: 并发首登撞唯一索引，复查既有绑定自愈",
				"provider_id", provider.ID, "account", account)
			rebound, ferr := dao.NewOIDCAccountBind().FirstByProviderSubject(ctx, provider.ID, identity.Subject)
			if ferr != nil {
				// 复查落空（对手事务同窗口回滚等罕见竞态）：收敛为保存失败
				// 业务码引导重试，不裸透 DB 层错误码
				if xerror.IsXCode(ferr, xcode.DBRecordNotFound) {
					return nil, xerror.NewXCode(ecode.ErrorSavedData, "登录并发冲突，请重试")
				}
				return nil, ferr
			}
			return s.loginViaBind(ctx, rebound, identity, opts...)
		}
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	// 默认 RBAC 角色授予：钩子注入且配置了 DefaultRoleID 才授；授予失败
	// 不连坐建号（行已落库），交由登录资格闸拒绝（11028 引导联系管理员）
	s.grantDefaultRole(ctx, provider, user.ID)

	emitAudit(ctx, objTypeBind, bind.ID, actionBindCreateUserBind, nil, toBindingEntity(bind))

	// 建号事务内写的角色关联需重载（UserRoles 未随事务回填内存对象）
	loaded, err := dao.NewVWUser().First(ctx, user.ID, "UserRoles")
	if err != nil {
		return nil, err
	}
	return s.issueLoginForBind(ctx, bind, loaded, identity, opts...)
}

// grantDefaultRole 自动建号的默认角色授予：显式 DefaultRoleID 优先；未配置时
// 经角色钩子 FallbackDefaultRoleID 查全局兜底角色。hook 未注入、兜底未注入、
// 兜底返回零值或查询失败均记 Warn 跳过（出厂无角色模块/未配置——登录资格闸
// 随后拒 11028）；BindRole 失败（角色被删/禁用）记 Warn 不回滚建号。
func (s *Service) grantDefaultRole(ctx context.Context, provider *model.OIDCProvider, userID uint) {
	hook, injected := registry.AdminRoleHookFunc()
	roleID := uint(0)
	if injected {
		roleID = provider.DefaultRoleID
		if roleID == 0 && hook.FallbackDefaultRoleID != nil {
			fallbackID, ferr := hook.FallbackDefaultRoleID(ctx)
			if ferr != nil {
				slog.WarnContext(ctx, "oidc: 兜底默认角色查询失败，交由登录资格闸拒绝",
					"user_id", userID, "provider_id", provider.ID, "err", ferr)
				return
			}
			roleID = fallbackID
		}
	}
	if roleID == 0 {
		slog.WarnContext(ctx, "oidc: 自动建号未授予默认角色，交由登录资格闸拒绝",
			"user_id", userID, "provider_id", provider.ID,
			"default_role_id", provider.DefaultRoleID, "hook_injected", injected)
		return
	}
	if err := hook.BindRole(ctx, userID, roleID); err != nil {
		slog.WarnContext(ctx, "oidc: 自动建号默认角色授予失败，交由登录资格闸拒绝",
			"user_id", userID, "role_id", roleID, "err", err)
	}
}

// loginViaBind 经既有绑定登录：载用户（含角色预载）→ 登录公共尾段（签发
// 成功才刷新快照与 last_login_at）→ 签发成功后空邮箱静默回填。
func (s *Service) loginViaBind(ctx context.Context, bind *model.OIDCAccountBind, identity *oidc.Identity, opts ...authsvc.LoginOption) (*CallbackResponse, error) {
	user, err := dao.NewVWUser().First(ctx, bind.UserID, "UserRoles")
	if err != nil {
		if xerror.IsXCode(err, xcode.DBRecordNotFound) {
			// 绑定残留而用户已删：登录不可达，提示管理员解绑后重绑
			return nil, xerror.NewXCode(moecode.OIDCUserNotBound, "绑定记录对应的平台账号已失效，请联系管理员处理")
		}
		return nil, err
	}
	resp, err := s.issueLoginForBind(ctx, bind, user, identity, opts...)
	if err != nil {
		return nil, err
	}
	// 邮箱静默回填放在签发成功之后：资格闸拒绝的登录不写资料
	s.backfillEmailIfEmpty(ctx, user.ID, identity.Email)
	return resp, nil
}

// backfillEmailIfEmpty 既有账号空邮箱的静默回填（loginViaBind 与 autoBind
// 两条「进既有账号」路径共用）：读行判空（非空即零写入，本地资料优先）→
// DAO 条件列更新（WHERE email=” 原子防并发覆盖）→ Warn-only——写失败不
// 连坐登录（邮箱属资料增强数据，非登录必需）。恒在登录签发成功之后调用。
func (s *Service) backfillEmailIfEmpty(ctx context.Context, userID uint, identityEmail string) {
	email := strings.TrimSpace(identityEmail)
	if email == "" {
		return
	}
	user, err := dao.NewVWUser().First(ctx, userID)
	if err != nil {
		slog.WarnContext(ctx, "oidc: 空邮箱回填前置查询失败", "user_id", userID, "err", err)
		return
	}
	if user.Email != "" {
		return
	}
	if _, err := dao.NewUser().UpdateEmailIfBlank(ctx, userID, truncateRunes(email, bindEmailMaxLen)); err != nil {
		slog.WarnContext(ctx, "oidc: 既有账号邮箱回填失败", "user_id", userID, "err", err)
	}
}

// issueLoginForBind 绑定登录公共尾段（既有绑定/自动匹配/自动建号三路径统一）：
// 状态闸与登录资格闸通过、会话签发成功后才刷新绑定快照与 last_login_at
// （「通过后才刷新」——被拒登录不推进最近登录时间）。
func (s *Service) issueLoginForBind(ctx context.Context, bind *model.OIDCAccountBind, user *model.VWUser, identity *oidc.Identity, opts ...authsvc.LoginOption) (*CallbackResponse, error) {
	resp, err := s.issueLogin(ctx, user, identity, opts...)
	if err != nil {
		return nil, err
	}
	s.refreshBindSnapshot(ctx, bind, identity)
	return resp, nil
}

// refreshBindSnapshot 刷新绑定的外部身份快照与最近登录时间（展示列随 IdP
// 最新 claims 推进；失败不连坐登录——快照属展示性数据）。
func (s *Service) refreshBindSnapshot(ctx context.Context, bind *model.OIDCAccountBind, identity *oidc.Identity) {
	now := time.Now()
	bind.Username = truncateRunes(identity.PreferredUsername, bindUsernameMaxLen)
	bind.Email = truncateRunes(strings.TrimSpace(identity.Email), bindEmailMaxLen)
	bind.Nickname = truncateRunes(identity.Name, bindNicknameMaxLen)
	bind.LastLoginAt = &now
	if err := dao.NewOIDCAccountBind().Save(ctx, bind); err != nil {
		slog.WarnContext(ctx, "oidc: 刷新绑定快照失败", "bind_id", bind.ID, "err", err)
	}
}

// issueLogin 登录公共尾段：状态闸（State==1）→ 管理端登录资格闸（与密码登录
// 同源裁决）→ 免密签发 TokenEntity。
func (s *Service) issueLogin(ctx context.Context, user *model.VWUser, _ *oidc.Identity, opts ...authsvc.LoginOption) (*CallbackResponse, error) {
	if user.State != 1 {
		return nil, xerror.NewXCode(moecode.OIDCUserDisabled)
	}
	if !authsvc.AdminLoginAllowed(ctx, user) {
		return nil, xerror.NewXCode(moecode.OIDCNoLoginRole)
	}

	token, err := new(authsvc.Service).IssueForUser(ctx, authsvc.AdminSession(), user, opts...)
	if err != nil {
		return nil, err
	}
	return &CallbackResponse{Mode: ModeLogin, Token: token}, nil
}

// SECTION: 共用辅助

// accountClaimValue 按 account_claim 白名单取自动匹配/建号的候选账号值：
// email 仅在 email_verified 时取（未验证邮箱绝不自动匹配，防抢注接管）。
func accountClaimValue(claim string, identity *oidc.Identity) string {
	switch claim {
	case "email":
		if identity.EmailVerified {
			return identity.Email
		}
		return ""
	case "sub":
		return identity.Subject
	default: // preferred_username（含缺省）
		return identity.PreferredUsername
	}
}

// ensureNotSuper 防超管自动接管判定：id==1、
// account 侧 CheckedGenre=RoleSuper（CurrentRole 兜底——Genres 不汇总
// CheckedGenre，脏数据形态「指向 super 而 user_roles 缺行」由本路拦下）、
// 角色侧 UserRoles 任一为 RoleSuper（Genres 汇总——多角色用户「当前选择」为
// 普通角色不豁免）、RBAC 钩子 IsSuper 任一命中即 11030；IsSuper 查库失败
// fail-secure 按超管拒绝。
func ensureNotSuper(ctx context.Context, user *model.VWUser) error {
	denied := func() error { return xerror.NewXCode(moecode.OIDCAutoBindSuperDenied) }

	if user.ID == 1 || user.CurrentRole() == attr.RoleSuper || slices.Contains(user.Genres(), int8(attr.RoleSuper)) {
		return denied()
	}
	if hook, injected := registry.AdminRoleHookFunc(); injected {
		isSuper, err := hook.IsSuper(ctx, user.ID)
		if err != nil {
			slog.WarnContext(ctx, "oidc: 超管判定查询失败，按拒绝处理", "user_id", user.ID, "err", err)
			return denied()
		}
		if isSuper {
			return denied()
		}
	}
	return nil
}

// bindSnapshot 绑定行构造（外部身份快照；UserID 由调用方或建号事务回填）。
// 快照按列宽 rune 截断，防 IdP claims 写爆列。
const (
	bindUsernameMaxLen = 128 // oidc_account_binds.username 列宽
	bindEmailMaxLen    = 255 // email 列宽
	bindNicknameMaxLen = 128 // nickname 列宽
)

func bindSnapshot(providerID, userID uint, identity *oidc.Identity) *model.OIDCAccountBind {
	return &model.OIDCAccountBind{
		ProviderID: providerID,
		UserID:     userID,
		Subject:    identity.Subject,
		Username:   truncateRunes(identity.PreferredUsername, bindUsernameMaxLen),
		Email:      truncateRunes(strings.TrimSpace(identity.Email), bindEmailMaxLen),
		Nickname:   truncateRunes(identity.Name, bindNicknameMaxLen),
		BindAt:     time.Now(),
	}
}

// cmpOr 依序取首个非空值。
func cmpOr(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
