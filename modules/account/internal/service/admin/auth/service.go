package auth

import (
	"context"
	"log/slog"
	"time"

	"github.com/gomooth/pkg/http/httpcontext"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	"server-api/shared/ecode"
)

type Service struct{}

type LoginOptions struct {
	clientIP  string
	userAgent string
	referer   string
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

func (s *Service) Login(ctx context.Context, in *CreateTokenRequest, opts ...LoginOption) (*TokenEntity, error) {
	opt := &LoginOptions{}
	for _, o := range opts {
		o(opt)
	}

	user, err := dao.NewVWUser().FirstByAccount(ctx, in.Account, "UserRoles")
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthParams)
	}

	if user.State != 1 {
		return nil, xerror.NewXCode(ecode.ErrorAuthParams)
	}

	if !adminLoginAllowed(ctx, user) {
		return nil, xerror.NewXCode(ecode.ErrorAuthParams)
	}

	if !userutil.Check(in.Password, user.Password) {
		return nil, xerror.NewXCode(ecode.ErrorAuthParams)
	}

	return s.makeToken(ctx, user, opt)
}

// adminLoginAllowed 管理端登录资格闸：经 registry 注入位反转——未注入=出厂
// genre 超管判定（行为与反转前逐字节等价）；授权模块（如 RBAC）注入后 gate
// 是登录资格的唯一裁决（genre 不再参与，细粒度授权由守卫角色段负责——两层
// 职责分离）。gate 契约见 registry.RegisterAdminLoginGate：fail-secure
// （查库失败按 false 折叠、不得 panic）。
func adminLoginAllowed(ctx context.Context, user *model.VWUser) bool {
	if gate, injected := registry.AdminLoginGate(); injected {
		return gate(ctx, user.ID)
	}
	return user.CurrentRole() == attr.RoleSuper
}

// issueToken 按会话形态签发凭证（纯签发、无登录副作用，登录与刷新共用）：
// stateless（默认）= 无状态 access（短寿命）+ refresh token（一次性轮换、
// 可撤销，独立键空间）；stateful = 有状态滑动会话。
func (s *Service) issueToken(ctx context.Context, user *model.VWUser, roles []httpcontext.IRole) (*TokenEntity, error) {
	secret := []byte(global.Config().App.Secret)
	jwtUser := httpcontext.User{ID: user.ID, Account: user.Account, Name: user.Nickname, Roles: roles}
	entity := &TokenEntity{}

	if helper.SessionMode() == helper.SessionModeStateless {
		refreshStore, err := helper.RefreshAdminStatefulStore()
		if err != nil {
			return nil, err
		}

		accessTk, err := jwt.NewTokenBuilder(secret, jwtUser).
			WithIssuer(global.Config().App.ID).
			WithExpiration(helper.AccessTokenTTL).
			Build()
		if err != nil {
			return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
		}
		refreshTk, err := jwt.NewTokenBuilder(secret, jwtUser).
			WithIssuer(global.Config().App.ID).
			WithExtendData("face", "admin"). // 面标识：跨面 refresh 在对端刷新点直接拒绝（不触发族吊销）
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
		entity.ExpireTime = int64(helper.AccessTokenTTL.Seconds())
		entity.RefreshExpire = int64(helper.SessionAbsoluteTTL.Seconds())
		return entity, nil
	}

	store, err := helper.AdminStatefulStore()
	if err != nil {
		return nil, err
	}
	tk, err := jwt.NewTokenBuilder(secret, jwtUser).
		WithIssuer(global.Config().App.ID).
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

func (s *Service) makeToken(ctx context.Context, user *model.VWUser, opt *LoginOptions) (*TokenEntity, error) {
	roles, roleTitles, err := user.Roles()
	if nil != err {
		return nil, err
	}

	entity, err := s.issueToken(ctx, user, roles)
	if err != nil {
		return nil, err
	}

	now := time.Now()
	user.LastLoginAt = &now
	user.LastLoginIP = opt.clientIP
	user.UpdatedAt = now
	if err := dao.NewUser().Save(ctx, user.ToUser()); nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
	}

	header := helper.APPHeaderFromContext(ctx)
	_ = dao.NewUserLoginLog().Create(ctx, &model.UserLoginLog{
		UserID:    user.ID,
		UserAgent: opt.userAgent,
		IP:        opt.clientIP,
		Referer:   opt.referer,

		UTMSource:   header.UTMSource(),
		UTMMedium:   header.UTMMedium(),
		UTMCampaign: header.UTMCampaign(),
		UTMTerm:     header.UTMTerm(),
		UTMContent:  header.UTMContent(),
	})

	entity.Profile = &ProfileEntity{
		ID:          user.ID,
		Name:        user.ShowName(),
		AvatarURL:   user.ShowAvatarURL(),
		CurrentRole: user.CurrentRole().String(),
		Roles:       roleTitles,
	}

	return entity, nil
}

func (s *Service) Logout(ctx context.Context) error {
	owner := helper.UserFromContext(ctx)
	if owner.GetID() == 0 {
		return nil
	}

	store, serr := helper.AdminStatefulStore()
	if serr != nil {
		return serr
	}
	if err := store.Clean(ctx, owner.GetID()); nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}

	// 无状态形态：同步清 refresh store（防 refresh 残留续命）
	if helper.SessionMode() == helper.SessionModeStateless {
		if refreshStore, serr := helper.RefreshAdminStatefulStore(); serr == nil {
			_ = refreshStore.Clean(ctx, owner.GetID())
		}
	}

	return nil
}

func (s *Service) ChangePwd(ctx context.Context, in *ChangePwdRequest) error {
	owner := helper.UserFromContext(ctx)
	if owner.GetID() == 0 {
		return xerror.NewXCode(xcode.Unauthorized)
	}

	user, err := dao.NewVWUser().First(ctx, owner.ID)
	if nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorRequestData)
	}

	if !userutil.Check(in.OldPassword, user.Password) {
		return xerror.New("原密码 错误")
	}

	password, err := userutil.Sum(in.NewPassword)
	if nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorPasswordFailed)
	}
	user.Password = password

	if err := dao.NewUser().Save(ctx, user.ToUser()); nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}

	_ = s.Logout(ctx)
	return nil
}

// RefreshToken 刷新访问凭证（无状态形态）：refresh token 一次性轮换（旧失效
// 新签发）。重放（token 本体有效但 store 已拒）触发族吊销——Clean 该用户全部
// refresh，防泄露续用。凭 refresh token 内的用户身份重签发（无登录副作用）。
func (s *Service) RefreshToken(ctx context.Context, in *CreateTokenRefreshRequest) (*TokenEntity, error) {
	tk, err := jwt.ParseRefreshTokenLoose(in.RefreshToken, helper.JWTOption())
	if err != nil {
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}
	user, err := tk.GetUser(attr.NewRole)
	if err != nil || user.GetID() == 0 {
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}
	if user.Extend["face"] != "admin" { // 对面签发的 refresh：直接拒绝，不触发本面族吊销（防误伤对端）
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}

	refreshStore, err := helper.RefreshAdminStatefulStore()
	if err != nil {
		return nil, err
	}
	if err := refreshStore.Check(ctx, user.ID, in.RefreshToken); err != nil {
		// 已轮换或吊销——重放特征：族吊销
		_ = refreshStore.Clean(ctx, user.ID)
		return nil, xerror.NewXCode(moecode.RefreshTokenInvalid)
	}
	if err := refreshStore.Remove(ctx, user.ID, in.RefreshToken); err != nil { // 轮换旧凭证（失败记日志：旧凭证残留一个窗口）
		slog.Warn("refresh rotate remove failed", slog.Uint64("userID", uint64(user.ID)), slog.Any("error", err))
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

	entity, err := s.issueToken(ctx, vw, roles)
	if err != nil {
		return nil, err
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
