package user

import (
	"context"
	"slices"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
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

func (s *Service) Create(ctx context.Context, in *CreateRequest) (*Entity, error) {
	// 判断重复：命中（err==nil）才折叠「已存在」；其余 DB 错误原样上抛
	//（连接故障误报「数据已存在」误导排障）
	if _, err := dao.NewVWUser().FirstByAccount(ctx, in.Account); err == nil {
		return nil, xerror.NewXCode(ecode.ErrorRecordExist)
	} else if !xerror.IsXCode(err, xcode.DBRecordNotFound) {
		return nil, err
	}

	pwd, err := userutil.Sum(in.Password)
	if nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorPasswordFailed)
	}

	record := model.User{
		Account:      in.Account,
		Nickname:     in.Nickname,
		AvatarURL:    in.AvatarURL,
		Password:     pwd,
		State:        1,
		CheckedGenre: checkedGenreFromRequest(in.Genres),
	}
	stat := model.UserStat{}
	if err := dao.NewUser().Create(ctx, genresFromRequest(in.Genres), &record, &stat); nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	return reloadEntity(ctx, record.ID)
}

func (s *Service) Modify(ctx context.Context, id uint, in *ModifyRequest) (*Entity, error) {
	if id == 0 {
		return nil, xerror.NewXCode(ecode.ErrorBadRequest)
	}

	record, err := dao.NewVWUser().First(ctx, id)
	if nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorRequestData)
	}

	// 按列变更集：只带本次要写的资料列；当前选择角色按新角色集重算
	changes := dao.UserChanges{
		Account:      record.Account,
		Nickname:     in.Nickname,
		AvatarURL:    in.AvatarURL,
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
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	return reloadEntity(ctx, id)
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
