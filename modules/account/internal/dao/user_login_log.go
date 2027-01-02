package dao

import (
	"context"
	"errors"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

type IUserLoginLog interface {
	Create(ctx context.Context, record *model.UserLoginLog) error
	Save(ctx context.Context, record *model.UserLoginLog) error
	First(ctx context.Context, id uint) (*model.UserLoginLog, error)
	FirstByUser(ctx context.Context, userID uint) (*model.UserLoginLog, error)
	Paginate(ctx context.Context, option dbquery.IQuery[filter.UserLoginLog]) ([]*model.UserLoginLog, uint, error)
}

type userLoginLog struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.UserLoginLog]
	searcher dbrepo.ISearcher[model.UserLoginLog, filter.UserLoginLog]
}

// NewUserLoginLog 构造登录日志 DAO（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewUserLoginLog() IUserLoginLog {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &userLoginLog{}
	}
	result := &userLoginLog{db: db}
	dao, err := dbrepo.NewDAO[model.UserLoginLog](db)
	if err != nil {
		return &userLoginLog{}
	}
	searcher, err := dbrepo.NewSearcher[model.UserLoginLog, filter.UserLoginLog](db,
		dbrepo.WithFilterTransfer[model.UserLoginLog, filter.UserLoginLog](result.buildFilter),
		dbrepo.WithSortMapping[model.UserLoginLog, filter.UserLoginLog](result.getSortMapping()),
	)
	if err != nil {
		return &userLoginLog{}
	}
	result.dao = dao
	result.searcher = searcher
	return result
}

func (u *userLoginLog) buildFilter(filter *filter.UserLoginLog, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = u.db.Model(model.UserLoginLog{})
	}

	if v := filter.UserID; v > 0 {
		db = db.Where("user_id = ?", v)
	}

	if len(filter.UserIDs) > 0 {
		db = db.Where("user_id IN (?)", filter.UserIDs)
	}

	return db
}

func (u *userLoginLog) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"created_at":   "created_at",
			"created_time": "created_at",
		}),
		dbquery.WithDefaultSort("created_at"),
	)
}

func (u *userLoginLog) Create(ctx context.Context, record *model.UserLoginLog) error {
	if u.dao == nil {
		return xerror.New("account dao.userLoginLog: database connection " + DBName() + " unavailable")
	}
	return u.dao.Create(ctx, record)
}

func (u *userLoginLog) Save(ctx context.Context, record *model.UserLoginLog) error {
	if u.dao == nil {
		return xerror.New("account dao.userLoginLog: database connection " + DBName() + " unavailable")
	}
	return u.dao.Save(ctx, record)
}

func (u *userLoginLog) First(ctx context.Context, id uint) (*model.UserLoginLog, error) {
	if u.dao == nil {
		return nil, xerror.New("account dao.userLoginLog: database connection " + DBName() + " unavailable")
	}
	return u.dao.First(ctx, id)
}

func (u *userLoginLog) FirstByUser(ctx context.Context, userID uint) (*model.UserLoginLog, error) {
	if u.db == nil {
		return nil, xerror.New("account dao.userLoginLog: database connection " + DBName() + " unavailable")
	}
	if userID == 0 {
		return nil, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var record model.UserLoginLog
	if err := u.db.WithContext(ctx).Where("user_id = ?", userID).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerror.NewXCode(xcode.DBRecordNotFound)
		}
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return &record, nil
}

func (u *userLoginLog) Paginate(ctx context.Context, option dbquery.IQuery[filter.UserLoginLog]) ([]*model.UserLoginLog, uint, error) {
	if u.searcher == nil {
		return nil, 0, xerror.New("account dao.userLoginLog: database connection " + DBName() + " unavailable")
	}
	return u.searcher.Paginate(ctx, option)
}
