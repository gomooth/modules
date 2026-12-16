package user

import (
	"context"
	"log/slog"
	"slices"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/pkg/http/jwt"
	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/registry"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/dao"
	moecode "server-api/modules/account/internal/ecode"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/helper"
	"server-api/modules/account/internal/model"
	sharedaudit "server-api/shared/audit"
	"server-api/shared/ecode"
)

type Service struct{}

// genresFromRequest 请求角色集转 DAO 入参：genre 0（RoleUser）是合法
// 角色直通；空列表由 request 校验与 DAO 双层拒绝（防误清角色）。
func genresFromRequest(in []uint8) []int8 {
	res := make([]int8, 0, len(in))
	for _, genre := range in {
		res = append(res, int8(genre))
	}
	return res
}

// checkedGenreFromRequest 请求角色集 → 当前选择角色（单值字段）：取提交角色
// 中的最大值，保证落在提交角色内（超管优先于普通用户），与种子管理员的
// 取值一致。空集返回 0——空集由请求校验与 DAO 入口拒绝，此处不裁决。
func checkedGenreFromRequest(in []uint8) uint8 {
	if len(in) == 0 {
		return 0
	}
	return slices.Max(in)
}

// checkedGenreOnModify 修改用户的当前选择角色：现值仍在新角色集内则保持，
// 否则取新角色集的最大值（与建用户同口径）。
func checkedGenreOnModify(current uint8, genres []uint8) uint8 {
	if slices.Contains(genres, current) {
		return current
	}
	return checkedGenreFromRequest(genres)
}

func (s *Service) Paginate(ctx context.Context, in *PaginateRequest) ([]*Entity, uint, error) {
	records, total, err := dao.NewVWUser().Paginate(ctx, dbquery.NewQuery(
		filter.User{
			AccountLike: in.Account,
			Keyword:     in.Keyword,
		},
		dbquery.WithSorts[filter.User](in.Sort),
		dbquery.WithOffsetPage[filter.User](in.Start, in.Limit),
	))
	if nil != err {
		return nil, 0, err
	}

	res := make([]*Entity, 0, len(records))
	for _, r := range records {
		res = append(res, toEntity(r))
	}

	return res, total, nil
}

// Create 建用户。授 super 须由超管操作者发起（11019），缺操作者身份按非超管
// 论；账号占用判定跨软删行（users.account 唯一索引不因软删释放），撞上已删
// 账号按账号名占位拒绝（11018）。
func (s *Service) Create(ctx context.Context, in *CreateRequest) (*Entity, error) {
	actor, _ := sharedaudit.ActorFrom(ctx)
	if !isSuperActor(ctx, actor) && slices.Contains(in.Genres, uint8(attr.RoleSuper)) {
		return nil, xerror.NewXCode(moecode.UserModifySuperDenied)
	}

	// 判断重复：命中（err==nil）才折叠「已存在」；其余 DB 错误原样上抛
	//（连接故障误报「数据已存在」误导排障）
	if _, err := dao.NewVWUser().FirstByAccount(ctx, in.Account); err == nil {
		return nil, xerror.NewXCode(ecode.ErrorRecordExist)
	} else if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
		return nil, err
	}

	// 占用判定须跨软删行：默认 scope 查不到的已删账号，重建仍撞唯一键——撞上
	// 即按账号名占位拒绝，不让数据库细节外泄
	exists, err := dao.NewUser().AccountExistsUnscoped(ctx, in.Account)
	if err != nil {
		return nil, err
	}
	if exists {
		return nil, xerror.NewXCode(moecode.UserAccountArchived)
	}

	pwd, err := userutil.Sum(in.Password)
	if nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorPasswordFailed)
	}

	record := model.User{
		Account:      in.Account,
		Nickname:     in.Nickname,
		AvatarURL:    in.AvatarURL,
		Email:        in.Email,
		Password:     pwd,
		State:        1,
		CheckedGenre: checkedGenreFromRequest(in.Genres),
	}
	stat := model.UserStat{}
	if err := dao.NewUser().Create(ctx, genresFromRequest(in.Genres), &record, &stat); nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	entity, err := reloadEntity(ctx, record.ID)
	if nil != err {
		return nil, err
	}
	emitAudit(ctx, entity.ID, actionUserCreate, nil, entity)

	return entity, nil
}

// Modify 改用户。防线裁决序（读出目标后、构造变更集前，彼此不可换序）：自
// 禁用（11016，缺操作者身份判不出是否自禁用，按 fail-secure 一律拒绝）先于
// 保留账号（11017）——固定主键 1 禁用自己落在自操作、不可禁用也不可去掉
// super 角色；再是超管保护（11019）——非超管操作者不得改超管目标（仅改昵称
// 也拒）、不得授 super（含自我提权）。缺操作者身份按非超管论：判不出来就不
// 放行。改名撞上已软删账号按账号名占位拒绝（11018）。
func (s *Service) Modify(ctx context.Context, id uint, in *ModifyRequest) (*Entity, error) {
	if id == 0 {
		return nil, xerror.NewXCode(ecode.ErrorBadRequest)
	}

	record, err := dao.NewVWUser().First(ctx, id, "UserRoles")
	if nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorRequestData)
	}

	// 修改前快照读出即固化，供落库后的领域审计（含改名的原账号）
	before := toEntity(record)

	actor, ok := sharedaudit.ActorFrom(ctx)
	// 无操作者身份时无法判定是否自禁用，按 fail-secure 一律拒绝
	if in.State == 0 && (!ok || actor.UserID == id) {
		return nil, xerror.NewXCode(moecode.UserSelfOperationDenied)
	}
	if id == 1 && in.State == 0 {
		return nil, xerror.NewXCode(moecode.UserDeleteSuperDenied)
	}
	// 保留账号须始终持有 super 角色——超管基数 ≥1 的锚点
	if id == 1 && !slices.Contains(in.Genres, uint8(attr.RoleSuper)) {
		return nil, xerror.NewXCode(moecode.UserDeleteSuperDenied)
	}
	actorSuper := isSuperActor(ctx, actor)
	if isSuperUser(ctx, id, record) && !actorSuper {
		return nil, xerror.NewXCode(moecode.UserModifySuperDenied)
	}
	if !actorSuper && slices.Contains(in.Genres, uint8(attr.RoleSuper)) {
		return nil, xerror.NewXCode(moecode.UserModifySuperDenied)
	}

	// 记写入前状态供落库后判定踢下线触发（禁用 / 降权即时失效——无状态
	// access 签发后不可吊销，封禁标记压平残余窗口）
	wasActive := record.State == 1
	hadSuper := record.HasRole(uint8(attr.RoleSuper))

	// 按列变更集：只带本次要写的资料列；当前选择角色按新角色集重算
	changes := dao.UserChanges{
		Account:      record.Account,
		Nickname:     in.Nickname,
		AvatarURL:    in.AvatarURL,
		Email:        in.Email,
		State:        in.State,
		CheckedGenre: checkedGenreOnModify(record.CheckedGenre, in.Genres),
	}

	// 修改名称
	if record.Account != in.Account {
		// 判断重复
		_, err := dao.NewVWUser().FirstByAccount(ctx, in.Account)
		if err == nil {
			return nil, xerror.NewXCode(ecode.ErrorRecordExist)
		} else if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
			return nil, err
		}

		// 占用判定须跨软删行：默认 scope 查不到的已删账号，改名落去仍撞唯一键
		//——撞上即按账号名占位拒绝，不让数据库细节外泄
		exists, err := dao.NewUser().AccountExistsUnscoped(ctx, in.Account)
		if err != nil {
			return nil, err
		}
		if exists {
			return nil, xerror.NewXCode(moecode.UserAccountArchived)
		}

		changes.Account = in.Account
	}

	// 如果密码不为空，则修改密码
	if len(in.Password) != 0 {
		pwd, err := userutil.Sum(in.Password)
		if nil != err {
			return nil, xerror.WrapWithXCode(err, ecode.ErrorPasswordFailed)
		}
		changes.Password = pwd
	}

	if err := dao.NewUser().Update(ctx, id, changes, genresFromRequest(in.Genres)); nil != err {
		return nil, wrapUpdateErr(err)
	}

	// 踢下线触发（对比写入前状态）：禁用、或持 super 角色被移出 super（降权）
	// 即时失效管理端会话；重新启用则撤封禁标记即时恢复。两分支互斥、踢下线
	// 优先：「重启用并降权」合并在一次修改时只踢不解——否则解封会抵消刚打的
	// 标记，禁用前签发的 access 在残余寿命内重新放行
	if (in.State == 0 && wasActive) || (hadSuper && !slices.Contains(in.Genres, uint8(attr.RoleSuper))) {
		kickAdminSessions(ctx, id)
	} else if in.State == 1 && !wasActive {
		helper.UnblockAdminUser(ctx, id)
	}

	entity, err := reloadEntity(ctx, id)
	if nil != err {
		return nil, err
	}
	emitAudit(ctx, id, actionUserModify, before, entity)

	return entity, nil
}

// isSuperUser 判定目标用户是否超管（删除/禁用类操作的目标侧）：固定主键 1 是
// 保留账号恒超管；角色模块经 registry 登记了判定钩子时以钩子为准（角色行
// 不再参与——RBAC 子管理员等非 genre 口径由钩子裁决）；未登记回落出厂的角色
// 行判定。失败方向有意与操作者侧相反：钩子出错按超管处理——判不出来就不删
// （宁可少删，不可误删超管）。
func isSuperUser(ctx context.Context, id uint, u *model.VWUser) bool {
	if id == 1 {
		return true
	}
	if h, ok := registry.AdminRoleHookFunc(); ok && h.IsSuper != nil {
		super, err := h.IsSuper(ctx, id)
		return err != nil || super
	}
	return u.HasRole(uint8(attr.RoleSuper))
}

// isSuperActor 判定操作者是否超管（自操作类防线的操作者侧）：固定主键 1 恒
// 超管；钩子登记时以钩子为准；未登记按库内角色行判定。失败方向：钩子出错
// 与读库失败均按非超管处理——判不出来就不放行（宁可拒绝，不可把普通用户
// 当超管放行）。
func isSuperActor(ctx context.Context, actor sharedaudit.Actor) bool {
	if actor.UserID == 1 {
		return true
	}
	if h, ok := registry.AdminRoleHookFunc(); ok && h.IsSuper != nil {
		super, err := h.IsSuper(ctx, actor.UserID)
		return err == nil && super
	}
	record, err := dao.NewVWUser().First(ctx, actor.UserID, "UserRoles")
	if err != nil {
		return false
	}
	return record.HasRole(uint8(attr.RoleSuper))
}

// Delete 软删用户并即时踢下线其管理端会话。防线裁决序：保留账号与超管目标
// （11017）先于自操作（11016）——固定主键 1 删自己也落在超管保护；ctx 未带
// 操作者身份恒拒绝——缺身份不得退化成任何调用方都能删。
func (s *Service) Delete(ctx context.Context, id uint) error {
	if id == 0 {
		return xerror.NewXCode(ecode.ErrorBadRequest)
	}

	record, err := dao.NewVWUser().First(ctx, id, "UserRoles")
	if nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorRequestData)
	}

	actor, ok := sharedaudit.ActorFrom(ctx)
	if !ok {
		return xerror.NewXCode(ecode.ErrorBadRequest, "缺少操作者身份")
	}

	if isSuperUser(ctx, id, record) {
		return xerror.NewXCode(moecode.UserDeleteSuperDenied)
	}
	if actor.UserID == id {
		return xerror.NewXCode(moecode.UserSelfOperationDenied)
	}

	// 快照读出即固化（软删后默认 scope 读不到；快照取自内存 record，事件
	// 后移无读取障碍）
	before := toEntity(record)

	if err := dao.NewUser().SoftDelete(ctx, id); nil != err {
		return xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	// 事件只在软删成功后发出（与建号/修改「成功才发」对称——软删失败不得
	// 落「已删除」审计）
	emitAudit(ctx, id, actionUserDelete, before, nil)

	kickAdminSessions(ctx, id)

	return nil
}

// wrapUpdateErr 改用户落库错误出口：撞唯一约束折叠为账号占用码——占用预检
// 通过后、落库前账号被并发请求占住（改名竞态），预检拦不住，由 users.account
// 唯一索引兜底；其余落库错误按保存失败包装。
func wrapUpdateErr(err error) error {
	if dao.IsUniqueConstraintErr(err) {
		return xerror.NewXCode(moecode.UserAccountArchived)
	}
	return xerror.WrapWithXCode(err, ecode.ErrorSavedData)
}

// kickAdminSessions 管理端即时踢下线：打短期封禁标记（无状态 access 寿命内
// 即 401），并清理管理端有状态会话与 refresh token 两个 store（只影响管理端，
// 用户端不连坐）。被降权用户在标记 TTL 内重新登录也会被同一标记挡在管理端外
// （标记按用户 id、不分新旧 token）——有意的安全取舍。Redis 未装配
// （ErrSessionRedisDisabled）静默降级——登录与刷新防线仍在数据库状态；其余
// 失败记 Warn 不阻断业务（不影响修改本身的成功）。落库已提交后请求可能随即
// 被取消：Redis 写与会话清理换用脱离取消的 ctx（踢下线不因请求取消静默落空），
// 日志仍挂原 ctx 保链路。
func kickAdminSessions(ctx context.Context, userID uint) {
	opCtx := context.WithoutCancel(ctx)
	helper.BlockAdminUser(opCtx, userID)

	for _, open := range []func() (jwt.StatefulStore, error){
		helper.AdminStatefulStore,
		helper.RefreshAdminStatefulStore,
	} {
		store, err := open()
		if err != nil {
			// Redis 未装配属合法形态（无状态登录不依赖会话 store），静默跳过
			if !xerror.IsErrorCode(err, helper.ErrSessionRedisDisabled.ErrorCode()) {
				slog.WarnContext(ctx, "kick admin sessions: open session store failed", "user_id", userID, "err", err)
			}
			continue
		}
		if err := store.Clean(opCtx, userID); err != nil {
			slog.WarnContext(ctx, "kick admin sessions: clean session store failed", "user_id", userID, "err", err)
		}
	}
}

// reloadEntity 落库后按主键重新加载用户（含角色关联）并转响应实体：响应
// 回显库内真实数据——角色行在事务内写入，创建时的内存记录不带角色关联、
// 修改时的记录还是写入前读出的角色集合。
func reloadEntity(ctx context.Context, id uint) (*Entity, error) {
	stored, err := dao.NewVWUser().First(ctx, id, "UserRoles")
	if nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	return toEntity(stored), nil
}

// toEntity 视图模型 → 响应实体。
func toEntity(m *model.VWUser) *Entity {
	e := &Entity{
		ID:           m.ID,
		CreatedTime:  m.CreatedAt.Format("2006-01-02 15:04:05"),
		UpdatedTime:  m.UpdatedAt.Format("2006-01-02 15:04:05"),
		CheckedGenre: m.CheckedGenre,
		Account:      m.Account,
		Email:        m.Email,
		Nickname:     m.Nickname,
		Gender:       uint8(m.Gender),
		GenderText:   m.Gender.String(),
		AvatarURL:    m.ShowAvatarURL(),
		HasPassword:  m.HasPassword(),
		State:        m.State,
		StateText:    m.StateText(),
		LastLoginIP:  m.LastLoginIP,
		LastDriverNo: m.LastDriverNo,
		Genres:       m.Genres(),
	}
	if m.LastLoginAt != nil {
		e.LastLoginTime = m.LastLoginAt.Format("2006-01-02 15:04:05")
	}
	return e
}
