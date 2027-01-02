package dao

import (
	"context"
	"errors"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"server-api/internal/global"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

type IOpenApp interface {
	Create(ctx context.Context, record *model.OpenAPP) error
	Creates(ctx context.Context, records []*model.OpenAPP) error
	CreateOrUpdate(ctx context.Context, record *model.OpenAPP) error
	CreateOrUpdates(ctx context.Context, records []*model.OpenAPP) error
	Save(ctx context.Context, record *model.OpenAPP) error
	Delete(ctx context.Context, id uint) (int64, error)
	Remove(ctx context.Context, id uint) (int64, error)
	First(ctx context.Context, id uint) (*model.OpenAPP, error)
	FirstByAppID(ctx context.Context, appID string) (*model.OpenAPP, error)
	FirstByOrganization(ctx context.Context, organizationID uint) (*model.OpenAPP, error)
	All(ctx context.Context, option dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, error)
	List(ctx context.Context, option dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, error)
	Paginate(ctx context.Context, option dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, uint, error)
}

type openApp struct {
	db     *gorm.DB
	dao    dbrepo.IDAO[model.OpenAPP]
	search dbrepo.ISearcher[model.OpenAPP, filter.OpenAPP]
}

// NewOpenAPP 构造 OpenAPP DAO（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewOpenAPP() IOpenApp {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &openApp{}
	}
	result := &openApp{db: db}
	dao, err := dbrepo.NewDAO[model.OpenAPP](db)
	if err != nil {
		return &openApp{}
	}
	searcher, err := dbrepo.NewSearcher[model.OpenAPP, filter.OpenAPP](db,
		dbrepo.WithFilterTransfer[model.OpenAPP, filter.OpenAPP](result.buildFilter),
		dbrepo.WithSortMapping[model.OpenAPP, filter.OpenAPP](result.getSortMapping()),
	)
	if err != nil {
		return &openApp{}
	}
	result.dao = dao
	result.search = searcher
	return result
}

func (u *openApp) buildFilter(filter *filter.OpenAPP, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = u.db.Model(model.OpenAPP{})
	}

	if v := filter.ID; v > 0 {
		db = db.Where("id = ?", v)
	}
	if v := filter.IDs; len(v) > 0 {
		db = db.Where("id in (?)", v)
	}

	if v := filter.AppID; len(v) > 0 {
		db = db.Where("app_id = ?", v)
	}

	if v := filter.State; v != nil {
		db = db.Where("state = ?", v)
	}

	return db
}

func (u *openApp) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"created_at":   "created_at",
			"created_time": "created_at",
		}),
		dbquery.WithDefaultSort("created_at"),
	)
}

func (u *openApp) Create(ctx context.Context, record *model.OpenAPP) error {
	if u.dao == nil {
		return xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.dao.Create(ctx, record)
}

func (u *openApp) Creates(ctx context.Context, records []*model.OpenAPP) error {
	if u.dao == nil {
		return xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.dao.Creates(ctx, records)
}

func (u *openApp) CreateOrUpdate(ctx context.Context, record *model.OpenAPP) error {
	return u.CreateOrUpdates(ctx, []*model.OpenAPP{record})
}

func (u *openApp) CreateOrUpdates(ctx context.Context, records []*model.OpenAPP) error {
	if u.db == nil {
		return xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	// 验证参数
	if len(records) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}
	for _, record := range records {
		if record.ID > 0 || len(record.AppID) == 0 || len(record.AppSecret) == 0 {
			return xerror.NewXCode(xcode.DBRequestParamError)
		}
	}

	// 使用冲突更新
	if err := u.db.WithContext(ctx).Model(&model.OpenAPP{}).
		Clauses(clause.OnConflict{
			Columns: []clause.Column{{Name: "app_id"}},
			DoUpdates: clause.AssignmentColumns([]string{
				"app_secret", "state", "push_url", "push_qps_limit",
			}),
		}).CreateInBatches(records, 100).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return xerror.NewXCode(xcode.DBRecordNotFound)
		}
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}

	return nil
}

func (u *openApp) Save(ctx context.Context, record *model.OpenAPP) error {
	if u.dao == nil {
		return xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.dao.Save(ctx, record)
}

func (u *openApp) Delete(ctx context.Context, id uint) (int64, error) {
	if u.dao == nil {
		return 0, xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.dao.Delete(ctx, id)
}

func (u *openApp) Remove(ctx context.Context, id uint) (int64, error) {
	if u.dao == nil {
		return 0, xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.dao.Remove(ctx, id)
}

func (u *openApp) First(ctx context.Context, id uint) (*model.OpenAPP, error) {
	if u.dao == nil {
		return nil, xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.dao.First(ctx, id)
}

func (u *openApp) FirstByAppID(ctx context.Context, appID string) (*model.OpenAPP, error) {
	if u.db == nil {
		return nil, xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	if len(appID) == 0 {
		return nil, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var record model.OpenAPP
	if err := u.db.WithContext(ctx).Where("app_id = ?", appID).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerror.NewXCode(xcode.DBRecordNotFound)
		}
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return &record, nil
}

func (u *openApp) FirstByOrganization(ctx context.Context, organizationID uint) (*model.OpenAPP, error) {
	if u.db == nil {
		return nil, xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	if organizationID == 0 {
		return nil, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var record model.OpenAPP
	if err := u.db.WithContext(ctx).Where("organization_id = ?", organizationID).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerror.NewXCode(xcode.DBRecordNotFound)
		}
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return &record, nil
}

func (u *openApp) All(ctx context.Context, option dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, error) {
	if u.search == nil {
		return nil, xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.search.FindAll(ctx, option)
}

func (u *openApp) List(ctx context.Context, option dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, error) {
	if u.search == nil {
		return nil, xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.search.List(ctx, option)
}

func (u *openApp) Paginate(ctx context.Context, option dbquery.IQuery[filter.OpenAPP]) ([]*model.OpenAPP, uint, error) {
	if u.search == nil {
		return nil, 0, xerror.New("account dao.openApp: database connection " + DBName() + " unavailable")
	}
	return u.search.Paginate(ctx, option)
}
