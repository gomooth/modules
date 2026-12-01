package user

import (
	"context"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"github.com/zywaited/xcopy"

	"server-api/modules/account/internal/dao"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
	"server-api/shared/ecode"
)

type Service struct{}

func genresFromRequest(in []uint8) []int8 {
	res := make([]int8, 0)
	for _, genre := range in {
		if genre == 0 {
			continue
		}
		res = append(res, int8(genre))
	}
	return res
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

	var res []*Entity
	if err := xcopy.Copy(&res, records); nil != err {
		return nil, 0, xerror.WrapWithXCode(err, ecode.ErrorVOConverted)
	}

	return res, total, nil
}

func (s *Service) Create(ctx context.Context, in *CreateRequest) (*Entity, error) {
	// 判断重复
	_, err := dao.NewVWUser().FirstByAccount(ctx, in.Account)
	if nil == err || !xerror.IsXCode(err, xcode.DBRecordNotFound) {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorRecordExist)
	}

	pwd, err := userutil.Sum(in.Password)
	if nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorPasswordFailed)
	}

	record := model.User{
		Account:   in.Account,
		Nickname:  in.Nickname,
		AvatarURL: in.AvatarURL,
		Password:  pwd,
		State:     1,
	}
	stat := model.UserStat{}
	if err := dao.NewUser().Create(ctx, genresFromRequest(in.Genres), &record, &stat); nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	var res Entity
	if err := xcopy.Copy(&res, record); nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorVOConverted)
	}

	return &res, nil
}

func (s *Service) Modify(ctx context.Context, id uint, in *ModifyRequest) (*Entity, error) {
	if id == 0 {
		return nil, xerror.NewXCode(ecode.ErrorBadRequest)
	}

	record, err := dao.NewVWUser().First(ctx, id, "UserRoles")
	if nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorRequestData)
	}

	roles := make([]int8, 0)
	for _, role := range record.UserRoles {
		roles = append(roles, int8(role.Genre))
	}

	// 修改名称
	if record.Account != in.Account {
		// 判断重复
		_, err := dao.NewVWUser().FirstByAccount(ctx, in.Account)
		if nil == err || !xerror.IsXCode(err, xcode.DBRecordNotFound) {
			return nil, xerror.WrapWithXCode(err, ecode.ErrorRecordExist)
		}

		record.Account = in.Account
	}

	record.Nickname = in.Nickname
	record.AvatarURL = in.AvatarURL
	record.State = in.State

	// 如果密码不为空，则修改密码
	if len(in.Password) != 0 {
		pwd, err := userutil.Sum(in.Password)
		if nil != err {
			return nil, xerror.WrapWithXCode(err, ecode.ErrorPasswordFailed)
		}
		record.Password = pwd
	}

	if err := dao.NewUser().Update(ctx, record.ToUser(), genresFromRequest(in.Genres)); nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorSavedData)
	}

	var res Entity
	if err := xcopy.Copy(&res, record); nil != err {
		return nil, xerror.WrapWithXCode(err, ecode.ErrorVOConverted)
	}

	return &res, nil
}
