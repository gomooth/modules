// Package auth 会话链面无关服务：登录/登出/改密/刷新的归一实现。
// user/admin 两面的差异（面标识、登录闸、store 构造、软单端）经 Session
// 注入，面段薄包装预绑定差异件后导出与归一前一致的接口（controller 零改动）。
package auth

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/helper/apptypes"
	"server-api/modules/account/internal/model"
	"server-api/shared/ecode"
)

type Service struct{}

type LoginOptions struct {
	clientIP  string
	userAgent string
	referer   string
	utmHeader http.Header
}

type LoginOption func(*LoginOptions)

func WithClientIP(ip string) LoginOption {
	return func(o *LoginOptions) { o.clientIP = ip }
}

func WithUserAgent(ua string) LoginOption {
	return func(o *LoginOptions) { o.userAgent = ua }
}

func WithReferer(ref string) LoginOption {
	return func(o *LoginOptions) { o.referer = ref }
}

// WithUTMHeader 传入登录请求的原始请求头，供登录审计行提取 Utm-* 广告归因字段。
// 调用方（controller）从请求上取出后经此传入——服务层只接收请求自身的上下文，
// 不再能从上下文还原请求头。
func WithUTMHeader(h http.Header) LoginOption {
	return func(o *LoginOptions) { o.utmHeader = h }
}

func (s *Service) Login(ctx context.Context, sess *Session, in *CreateTokenRequest, opts ...LoginOption) (*TokenEntity, error) {
	user, err := dao.NewVWUser().FirstByAccount(ctx, in.Account, "UserRoles")
	if err != nil {
		// DB 故障与凭证错误对外同形（401 防枚举不破）；日志区分供排障
		if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
			slog.ErrorContext(ctx, "login account lookup failed (folded as auth failure)", "err", err)
		}
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthParams)
	}

	if user.State != 1 {
		return nil, xerror.NewXCode(ecode.ErrorAuthParams)
	}

	if !sess.LoginAllowed(ctx, user) {
		return nil, xerror.NewXCode(ecode.ErrorAuthParams)
	}

	if !userutil.Check(in.Password, user.Password) {
		return nil, xerror.NewXCode(ecode.ErrorAuthParams)
	}

	// 密码登录与免密签发共用登录尾段：闸（State/LoginAllowed）通过后行为同源
	return s.IssueForUser(ctx, sess, user, opts...)
}

// IssueForUser 免密认证签发入口（供第三方登录链复用）：调用方已完成
// State==1 与 LoginAllowed 闸校验，本方法承接 Login 尾段——软单端 Clean
// 旧 refresh 后签发并落登录副作用（last_login 更新、登录日志、Profile）。
func (s *Service) IssueForUser(ctx context.Context, sess *Session, user *model.VWUser, opts ...LoginOption) (*TokenEntity, error) {
	opt := &LoginOptions{}
	for _, o := range opts {
		o(opt)
	}

	// 软单端（KickOldRefresh 面）：签发前 Clean 旧 refresh——无状态 access
	// 最长残留一个短寿命周期。仅登录路径执行（刷新轮换路径不 Clean）。
	if sess.KickOldRefresh && helper.SessionMode() == helper.SessionModeStateless {
		refreshStore, err := sess.RefreshStore()
		if err != nil {
			return nil, err
		}
		_ = refreshStore.Clean(ctx, user.ID)
	}

	return s.makeToken(ctx, sess, user, opt)
}

// issueToken 按会话形态签发凭证（纯签发、无登录副作用，登录与刷新共用）：
// stateless（默认）= 无状态 access（短寿命）+ refresh token（一次性轮换、
// 可撤销，独立键空间）；stateful = 有状态滑动会话。
func (s *Service) issueToken(ctx context.Context, sess *Session, user *model.VWUser, roles []httpcontext.IRole) (*TokenEntity, error) {
	secret := []byte(global.Config().App.Secret)
	jwtUser := httpcontext.User{ID: user.ID, Account: user.Account, Name: user.Nickname, Roles: roles}
	entity := &TokenEntity{}

	if helper.SessionMode() == helper.SessionModeStateless {
		refreshStore, err := sess.RefreshStore()
		if err != nil {
			return nil, err
		}

		accessTk, err := jwt.NewTokenBuilder(secret, jwtUser).
			WithIssuer(global.Config().App.ID).
			WithExtendData("face", sess.Face). // 面标识：跨面 access 在对端 guard 面校验拒绝
			WithExpiration(helper.AccessTokenTTL()).
			Build()
		if err != nil {
			return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
		}
		refreshTk, err := jwt.NewTokenBuilder(secret, jwtUser).
			WithIssuer(global.Config().App.ID).
			WithExtendData("face", sess.Face). // 面标识：跨面 refresh 在对端刷新点直接拒绝（不触发族吊销）
			WithTokenType(jwt.TokenTypeRefresh).
			WithExpiration(helper.SessionAbsoluteTTL).
			WithStatefulStore(refreshStore).
			Build()
		if err != nil {
			return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
		}
		if entity.AccessToken, err = accessTk.ToString(ctx); err != nil {
			return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
		}
		if entity.RefreshToken, err = refreshTk.ToString(ctx); err != nil {
			return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
		}
		entity.ExpireTime = int64(helper.AccessTokenTTL().Seconds())
		entity.RefreshExpire = int64(helper.SessionAbsoluteTTL.Seconds())
		return entity, nil
	}

	store, err := sess.SessionStore()
	if err != nil {
		return nil, err
	}
	tk, err := jwt.NewTokenBuilder(secret, jwtUser).
		WithIssuer(global.Config().App.ID).
		WithExtendData("face", sess.Face). // 面标识：跨面 access 在对端 guard 面校验拒绝
		WithExpiration(helper.SessionAbsoluteTTL).
		WithIdleTTL(helper.SessionIdleTTL).
		WithStatefulStore(store).
		Build()
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
	}
	if entity.AccessToken, err = tk.ToString(ctx); err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
	}
	entity.ExpireTime = int64(helper.SessionAbsoluteTTL.Seconds())
	return entity, nil
}

func (s *Service) makeToken(ctx context.Context, sess *Session, user *model.VWUser, opt *LoginOptions) (*TokenEntity, error) {
	roles, roleTitles, err := user.Roles()
	if nil != err {
		return nil, err
	}

	entity, err := s.issueToken(ctx, sess, user, roles)
	if err != nil {
		return nil, err
	}

	if err := dao.NewUser().UpdateLoginAudit(ctx, user.ID, time.Now(), opt.clientIP); nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
	}

	// Utm-* 归因字段从调用方传入的请求头提取（未传则全零值，不 panic）
	var utm apptypes.APPHeader
	if opt.utmHeader != nil {
		if err := utm.BindHeader(opt.utmHeader); err != nil {
			slog.WarnContext(ctx, "login utm header bind failed", "err", err)
		}
	}
	if err := dao.NewUserLoginLog().Create(ctx, &model.UserLoginLog{
		UserID:    user.ID,
		UserAgent: opt.userAgent,
		IP:        opt.clientIP,
		Referer:   opt.referer,

		UTMSource:   utm.UTMSource(),
		UTMMedium:   utm.UTMMedium(),
		UTMCampaign: utm.UTMCampaign(),
		UTMTerm:     utm.UTMTerm(),
		UTMContent:  utm.UTMContent(),
	}); err != nil {
		// 登录日志失败不连坐登录（审计辅助数据），但留痕排障
		slog.WarnContext(ctx, "user login log create failed",
			slog.Uint64("userID", uint64(user.ID)), slog.Any("error", err))
	}

	entity.Profile = &ProfileEntity{
		ID:          user.ID,
		Name:        user.ShowName(),
		AvatarURL:   user.ShowAvatarURL(),
		CurrentRole: user.CurrentRole().String(),
		Roles:       roleTitles,
	}

	return entity, nil
}

func (s *Service) Logout(ctx context.Context, sess *Session) error {
	owner := helper.UserFromContext(ctx)
	if owner.GetID() == 0 {
		return nil
	}

	store, serr := sess.SessionStore()
	if serr != nil {
		return serr
	}
	if err := store.Clean(ctx, owner.GetID()); nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}

	// 无状态形态：同步清 refresh store（防 refresh 残留续命）
	if helper.SessionMode() == helper.SessionModeStateless {
		if refreshStore, serr := sess.RefreshStore(); serr == nil {
			_ = refreshStore.Clean(ctx, owner.GetID())
		}
	}

	return nil
}

func (s *Service) ChangePwd(ctx context.Context, sess *Session, in *ChangePwdRequest) error {
	owner := helper.UserFromContext(ctx)
	if owner.GetID() == 0 {
		return xerror.NewXCode(xcode.Unauthorized)
	}

	user, err := dao.NewVWUser().First(ctx, owner.ID)
	if nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorRequestData)
	}

	// 无本地密码（OIDC 托管账号）拦截：本地改密无从校验旧密码，明确拒绝
	// 引导走 IdP 改密，不落入 OldPasswordMismatch（11014）的误导语义
	if !user.HasPassword() {
		return xerror.NewXCode(moecode.OIDCNoLocalPassword)
	}

	if !userutil.Check(in.OldPassword, user.Password) {
		return xerror.NewXCode(moecode.OldPasswordMismatch)
	}

	password, err := userutil.Sum(in.NewPassword)
	if nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorPasswordFailed)
	}

	if err := dao.NewUser().UpdatePassword(ctx, user.ID, password); nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}

	// 改密成功后清会话失败仅告警（改密已成功，清会话失败不回滚凭据变更）
	if err := s.Logout(ctx, sess); err != nil {
		slog.WarnContext(ctx, "logout sessions after password change failed", "err", err)
	}
	return nil
}

// RefreshToken 刷新访问凭证（无状态形态）：refresh token 一次性轮换（旧失效
// 新签发）。重放（token 本体有效但 store 已拒）触发族吊销——Clean 该用户全部
// refresh，防泄露续用。凭 refresh token 内的用户身份重签发（无登录副作用）。
func (s *Service) RefreshToken(ctx context.Context, sess *Session, in *CreateTokenRefreshRequest) (*TokenEntity, error) {
	tk, err := jwt.ParseRefreshTokenLoose(in.RefreshToken, helper.JWTOption())
	if err != nil {
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}
	user, err := tk.GetUser(attr.NewRole)
	if err != nil || user.GetID() == 0 {
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}
	if user.Extend["face"] != sess.Face { // 对面签发的 refresh：直接拒绝，不触发本面族吊销（防误伤对端）
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}

	refreshStore, err := sess.RefreshStore()
	if err != nil {
		return nil, err
	}

	// per-user 轮换互斥先于 Check：并发轮换（多槽面 Check 与 Save 的窗口
	// 内会分叉出并存凭证谱系、族吊销永不触发）在互斥下恰一胜出；败者拿不
	// 到锁即 fail-secure 拒绝——不族吊销（胜者新凭证无辜，客户端重试即用
	// 胜者响应的新凭证）。锁必须在 Check 之前：锁若在 Check 之后，被调度
	// 延迟的败者会在胜者删旧之后才 Check，误入「重放→族吊销」清掉胜者新
	// 凭证。
	if sess.RotateMutex != nil {
		release, acquired := sess.RotateMutex(ctx, user.ID)
		if !acquired {
			return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
		}
		defer release()
	}

	if err := refreshStore.Check(ctx, user.ID, in.RefreshToken); err != nil {
		// 已轮换或吊销——重放特征：族吊销（持锁被拒的败者到不了这里；
		// 互斥放行后才抵达的迟到者按重放处置）
		_ = refreshStore.Clean(ctx, user.ID)
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}

	vw, err := dao.NewVWUser().First(ctx, user.ID, "UserRoles") // 刷新重签发需角色关联（与登录查询同款预载）
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
	}
	if vw.State != 1 { // 封禁闸（与登录同款）：封禁用户不得经 refresh 续命，族吊销后拒绝
		_ = refreshStore.Clean(ctx, user.ID)
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}
	roles, roleTitles, err := vw.Roles()
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
	}

	// 轮换原子序：先签发写入新凭证、成功后才删旧（任一步失败旧凭证保留，
	// 用户可重试）。user 单槽 store 写新即覆盖旧、Remove 退化 no-op；admin
	// 多槽短暂共存由 Check 失败即族吊销兜底。删除失败容忍（旧凭证残留一
	// 个窗口，记日志）。
	entity, err := s.issueToken(ctx, sess, vw, roles)
	if err != nil {
		return nil, err
	}
	if err := refreshStore.Remove(ctx, user.ID, in.RefreshToken); err != nil {
		slog.Warn("refresh rotate remove failed", slog.Uint64("userID", uint64(user.ID)), slog.Any("error", err))
	}
	entity.Profile = &ProfileEntity{
		ID:          vw.ID,
		Name:        vw.ShowName(),
		AvatarURL:   vw.ShowAvatarURL(),
		CurrentRole: vw.CurrentRole().String(),
		Roles:       roleTitles,
	}
	return entity, nil
}
