package dao

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

type IVWUser interface {
	First(ctx context.Context, id uint, preloads ...string) (*model.VWUser, error)
	FirstByAccount(ctx context.Context, account string, preloads ...string) (*model.VWUser, error)
	FirstThirdOpenID(ctx context.Context, third attr.UserFromPlatform, appID string, userID uint) (string, string, error)
	All(ctx context.Context, option dbquery.IQuery[filter.User]) ([]*model.VWUser, error)
	List(ctx context.Context, option dbquery.IQuery[filter.User]) ([]*model.VWUser, error)
	Paginate(ctx context.Context, option dbquery.IQuery[filter.User]) ([]*model.VWUser, uint, error)
	ListRoles(ctx context.Context, id uint) ([]*model.UserRole, error)
}

type vwUser struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.VWUser]
	searcher dbrepo.ISearcher[model.VWUser, filter.User]
}

func NewVWUser() IVWUser {
	result := &vwUser{}

	db, _ := global.Database().Get(DBName())
	dao, _ := dbrepo.NewDAO[model.VWUser](db)
	searcher, _ := dbrepo.NewSearcher[model.VWUser, filter.User](db,
		dbrepo.WithFilterTransfer[model.VWUser, filter.User](result.buildFilter),
		dbrepo.WithSortMapping[model.VWUser, filter.User](result.getSortMapping()),
	)

	return &vwUser{
		db:       db,
		dao:      dao,
		searcher: searcher,
	}
}

func (u *vwUser) buildFilter(filter *filter.User, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = u.db.Model(model.VWUser{})
	}

	// 账号
	if v := filter.Account; len(v) > 0 {
		db = db.Where("account = ?", v)
	}

	// 账号
	if v := filter.AccountLike; len(v) > 0 {
		vv := fmt.Sprintf("%%%s%%", v)
		db = db.Where("account like ?", vv)
	}

	// 关键词：账号/昵称/邮箱 三列模糊，通配符按字面匹配
	if v := filter.Keyword; len(v) > 0 {
		like := "%" + escapeLike(v) + "%"
		db = db.Where("(account LIKE ? ESCAPE '!' OR nickname LIKE ? ESCAPE '!' OR email LIKE ? ESCAPE '!')", like, like, like)
	}

	return db
}

// escapeLike LIKE 关键词转义：! 自身先翻倍，% 与 _ 前插转义符，配合
// ESCAPE '!' 使关键词里的通配符按字面匹配（用户输入 % 不得变成"任意串"）。
func escapeLike(s string) string {
	s = strings.ReplaceAll(s, "!", "!!")
	s = strings.ReplaceAll(s, "%", "!%")
	s = strings.ReplaceAll(s, "_", "!_")
	return s
}

func (u *vwUser) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"created_at":   "created_at",
			"created_time": "created_at",
		}),
		dbquery.WithDefaultSort("created_at"),
	)
}

func (u *vwUser) First(ctx context.Context, id uint, preloads ...string) (*model.VWUser, error) {
	return u.dao.FirstWith(ctx, id, preloads...)
}

func (u *vwUser) FirstByAccount(ctx context.Context, account string, preloads ...string) (*model.VWUser, error) {
	if len(account) == 0 {
		return nil, xerror.NewXCode(xcode.DBRequestParamError)
	}

	db := u.db.WithContext(ctx).Where("account = ?", account)
	for _, preload := range preloads {
		db = db.Preload(preload)
	}

	var record model.VWUser
	if err := db.First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerror.NewXCode(xcode.DBRecordNotFound)
		}
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return &record, nil
}

// FirstThirdOpenID 获取三方平台用户 unionID/openID
// 返回：unionID, openID, error
func (u *vwUser) FirstThirdOpenID(ctx context.Context, third attr.UserFromPlatform, appID string, userID uint) (
	string /*unionID*/, string /*openID*/, error,
) {
	switch third {
	case attr.UserFromPlatformWechat:
		var record model.UserWechat
		if err := u.db.WithContext(ctx).Model(model.UserWechat{}).
			Where("app_id = ?", appID).
			Where("user_id = ?", userID).
			First(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", "", xerror.WrapStatus(err, xcode.DBRecordNotFound)
			}
			return "", "", xerror.WrapStatus(err, xcode.DBFailed)
		}
		return record.UnionID, record.OpenID, nil
	case attr.UserFromPlatformAlipay:
		var record model.UserAlipay
		if err := u.db.WithContext(ctx).Model(model.UserAlipay{}).
			Where("app_id = ?", appID).
			Where("user_id = ?", userID).
			First(&record).Error; err != nil {
			if errors.Is(err, gorm.ErrRecordNotFound) {
				return "", "", xerror.WrapStatus(err, xcode.DBRecordNotFound)
			}
			return "", "", xerror.WrapStatus(err, xcode.DBFailed)
		}
		return record.UnionID, record.OpenID, nil
	default:
		return "", "", xerror.New("not supported")
	}
}

func (u *vwUser) All(ctx context.Context, option dbquery.IQuery[filter.User]) ([]*model.VWUser, error) {
	return u.searcher.FindAll(ctx, option)
}

func (u *vwUser) List(ctx context.Context, option dbquery.IQuery[filter.User]) ([]*model.VWUser, error) {
	return u.searcher.List(ctx, option)
}

func (u *vwUser) Paginate(ctx context.Context, option dbquery.IQuery[filter.User]) ([]*model.VWUser, uint, error) {
	return u.searcher.Paginate(ctx, option)
}

func (u *vwUser) ListRoles(ctx context.Context, id uint) ([]*model.UserRole, error) {
	db := u.db.WithContext(ctx).Model(model.UserRole{}).
		Where("user_id = ?", id)

	var records []*model.UserRole
	if err := db.Order("id ASC").Find(&records).Error; err != nil {
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}

	return records, nil
}
