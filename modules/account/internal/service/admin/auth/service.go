package auth

import (
	"context"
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

func (s *Service) makeToken(ctx context.Context, user *model.VWUser, opt *LoginOptions) (*TokenEntity, error) {
	roles, roleTitles, err := user.Roles()
	if nil != err {
		return nil, err
	}

	duration := 1 * 24 * time.Hour
	store, err := helper.AdminStatefulStore()
	if err != nil {
		return nil, err
	}
	tk, err := jwt.NewTokenBuilder(
		[]byte(global.Config().App.Secret),
		httpcontext.User{
			ID:      user.ID,
			Account: user.Account,
			Name:    user.Nickname,
			Roles:   roles,
		},
	).WithIssuer(global.Config().App.ID).
		WithExpiration(duration).
		WithStatefulStore(store).
		Build()
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
	}

	tokenStr, err := tk.ToString(ctx)
	if err != nil {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorAuthFailed)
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

	return &TokenEntity{
		AccessToken: tokenStr,
		ExpireTime:  int64(duration.Seconds()),
		Profile: &ProfileEntity{
			ID:          user.ID,
			Name:        user.ShowName(),
			AvatarURL:   user.ShowAvatarURL(),
			CurrentRole: user.CurrentRole().String(),
			Roles:       roleTitles,
		},
	}, nil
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
