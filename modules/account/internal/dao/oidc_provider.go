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

type IOIDCProvider interface {
	First(ctx context.Context, id uint) (*model.OIDCProvider, error)
	FirstByName(ctx context.Context, name string) (*model.OIDCProvider, error)
	List(ctx context.Context, option dbquery.IQuery[filter.OIDCProvider]) ([]*model.OIDCProvider, error)
	ListEnabled(ctx context.Context) ([]*model.OIDCProvider, error)
	Create(ctx context.Context, record *model.OIDCProvider) error
	Save(ctx context.Context, record *model.OIDCProvider) error
	Delete(ctx context.Context, id uint) (int64, error)
	// BindCounts 批量统计各身份源的未解绑绑定数（键缺失=0，软删行不计入）
	BindCounts(ctx context.Context, providerIDs []uint) (map[uint]int64, error)
}

type oidcProvider struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.OIDCProvider]
	searcher dbrepo.ISearcher[model.OIDCProvider, filter.OIDCProvider]
}

// NewOIDCProvider 构造 OIDC 身份源 DAO（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewOIDCProvider() IOIDCProvider {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &oidcProvider{}
	}
	result := &oidcProvider{db: db}
	dao, err := dbrepo.NewDAO[model.OIDCProvider](db)
	if err != nil {
		return &oidcProvider{}
	}
	searcher, err := dbrepo.NewSearcher[model.OIDCProvider, filter.OIDCProvider](db,
		dbrepo.WithFilterTransfer[model.OIDCProvider, filter.OIDCProvider](result.buildFilter),
		dbrepo.WithSortMapping[model.OIDCProvider, filter.OIDCProvider](result.getSortMapping()),
	)
	if err != nil {
		return &oidcProvider{}
	}
	result.dao = dao
	result.searcher = searcher
	return result
}

func (p *oidcProvider) buildFilter(filter *filter.OIDCProvider, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = p.db.Model(model.OIDCProvider{})
	}

	if v := filter.ID; v > 0 {
		db = db.Where("id = ?", v)
	}
	if v := filter.IDs; len(v) > 0 {
		db = db.Where("id in (?)", v)
	}

	// 标识名（精确）
	if v := filter.Name; len(v) > 0 {
		db = db.Where("name = ?", v)
	}

	// 启用态（指针：false 也是有效筛选值）
	if v := filter.Enabled; v != nil {
		db = db.Where("enabled = ?", *v)
	}

	return db
}

func (p *oidcProvider) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"id":         "id",
			"created_at": "created_at",
			"sort_order": "sort_order",
			"name":       "name",
		}),
		dbquery.WithDefaultSort("id"),
	)
}

func (p *oidcProvider) First(ctx context.Context, id uint) (*model.OIDCProvider, error) {
	if p.dao == nil {
		return nil, xerror.New("account dao.oidcProvider: database connection " + DBName() + " unavailable")
	}
	return p.dao.First(ctx, id)
}

func (p *oidcProvider) FirstByName(ctx context.Context, name string) (*model.OIDCProvider, error) {
	if p.db == nil {
		return nil, xerror.New("account dao.oidcProvider: database connection " + DBName() + " unavailable")
	}
	if len(name) == 0 {
		return nil, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var record model.OIDCProvider
	if err := p.db.WithContext(ctx).Where("name = ?", name).First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerror.NewXCode(xcode.DBRecordNotFound)
		}
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return &record, nil
}

func (p *oidcProvider) List(ctx context.Context, option dbquery.IQuery[filter.OIDCProvider]) ([]*model.OIDCProvider, error) {
	if p.searcher == nil {
		return nil, xerror.New("account dao.oidcProvider: database connection " + DBName() + " unavailable")
	}
	return p.searcher.List(ctx, option)
}

// ListEnabled 启用态身份源列表（登录页/可用绑定列表展示序：sort_order 升序，
// 同序按 id ASC）。
func (p *oidcProvider) ListEnabled(ctx context.Context) ([]*model.OIDCProvider, error) {
	if p.db == nil {
		return nil, xerror.New("account dao.oidcProvider: database connection " + DBName() + " unavailable")
	}
	var records []*model.OIDCProvider
	if err := p.db.WithContext(ctx).
		Where("enabled = ?", true).
		Order("sort_order ASC, id ASC").
		Find(&records).Error; err != nil {
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return records, nil
}

// Create 身份源写入：先清同标识名的软删撞键行再落新行（唯一索引为全量唯一、
// 不豁免软删行——先清后插让软删同名可重建，三方言一致）。
func (p *oidcProvider) Create(ctx context.Context, record *model.OIDCProvider) error {
	if p.db == nil {
		return xerror.New("account dao.oidcProvider: database connection " + DBName() + " unavailable")
	}
	if record == nil {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}
	return p.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Unscoped().
			Where("name = ? AND deleted_at IS NOT NULL", record.Name).
			Delete(&model.OIDCProvider{}).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
		if err := tx.Create(record).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
		return nil
	})
}

func (p *oidcProvider) Save(ctx context.Context, record *model.OIDCProvider) error {
	if p.dao == nil {
		return xerror.New("account dao.oidcProvider: database connection " + DBName() + " unavailable")
	}
	return p.dao.Save(ctx, record)
}

func (p *oidcProvider) Delete(ctx context.Context, id uint) (int64, error) {
	if p.dao == nil {
		return 0, xerror.New("account dao.oidcProvider: database connection " + DBName() + " unavailable")
	}
	return p.dao.Delete(ctx, id)
}

// BindCounts 批量统计身份源的未解绑绑定数（列表页已绑定人数列一次取齐，
// 避免逐行 Count）；软删绑定不计入，返回 map 键缺省视为 0。
func (p *oidcProvider) BindCounts(ctx context.Context, providerIDs []uint) (map[uint]int64, error) {
	if p.db == nil {
		return nil, xerror.New("account dao.oidcProvider: database connection " + DBName() + " unavailable")
	}
	counts := make(map[uint]int64, len(providerIDs))
	if len(providerIDs) == 0 {
		return counts, nil
	}

	type bindCountRow struct {
		ProviderID uint
		Cnt        int64
	}
	rows := make([]bindCountRow, 0)
	if err := p.db.WithContext(ctx).Model(model.OIDCAccountBind{}).
		Select("provider_id, count(id) AS cnt").
		Where("provider_id IN (?)", providerIDs).
		Group("provider_id").
		Find(&rows).Error; err != nil {
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}

	for _, row := range rows {
		counts[row.ProviderID] = row.Cnt
	}
	return counts, nil
}
