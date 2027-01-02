package dao

import (
	"context"
	"errors"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/account/internal/filter"
	"server-api/modules/account/internal/model"
)

type IOIDCAccountBind interface {
	First(ctx context.Context, id uint) (*model.OIDCAccountBind, error)
	FirstByProviderSubject(ctx context.Context, providerID uint, subject string) (*model.OIDCAccountBind, error)
	FirstByProviderUser(ctx context.Context, providerID uint, userID uint) (*model.OIDCAccountBind, error)
	ListByUser(ctx context.Context, userID uint) ([]*model.OIDCAccountBind, error)
	CountByUser(ctx context.Context, userID uint) (int64, error)
	CountByProvider(ctx context.Context, providerID uint) (int64, error)
	Paginate(ctx context.Context, option dbquery.IQuery[filter.OIDCBind]) ([]*model.OIDCAccountBind, uint, error)
	Create(ctx context.Context, record *model.OIDCAccountBind) error
	Save(ctx context.Context, record *model.OIDCAccountBind) error
	Delete(ctx context.Context, id uint) (int64, error)
	// CreateUserAndBind 自动建号+绑定同事务：users/user_stats/user_roles/
	// oidc_account_binds 四表齐写（stat 与 bind 的 UserID 由事务内回填），
	// 绑定撞唯一索引时整事务回滚，不遗留孤儿用户行。
	CreateUserAndBind(ctx context.Context, user *model.User, stat *model.UserStat, genres []int8, bind *model.OIDCAccountBind) error
}

type oidcAccountBind struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.OIDCAccountBind]
	searcher dbrepo.ISearcher[model.OIDCAccountBind, filter.OIDCBind]
}

// NewOIDCAccountBind 构造 OIDC 绑定 DAO（连接不可达时返回零值 DAO——方法内守卫报错）。
func NewOIDCAccountBind() IOIDCAccountBind {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return &oidcAccountBind{}
	}
	result := &oidcAccountBind{db: db}
	dao, err := dbrepo.NewDAO[model.OIDCAccountBind](db)
	if err != nil {
		return &oidcAccountBind{}
	}
	searcher, err := dbrepo.NewSearcher[model.OIDCAccountBind, filter.OIDCBind](db,
		dbrepo.WithFilterTransfer[model.OIDCAccountBind, filter.OIDCBind](result.buildFilter),
		dbrepo.WithSortMapping[model.OIDCAccountBind, filter.OIDCBind](result.getSortMapping()),
	)
	if err != nil {
		return &oidcAccountBind{}
	}
	result.dao = dao
	result.searcher = searcher
	return result
}

func (b *oidcAccountBind) buildFilter(filter *filter.OIDCBind, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = b.db.Model(model.OIDCAccountBind{})
	}

	if v := filter.ID; v > 0 {
		db = db.Where("id = ?", v)
	}
	if v := filter.IDs; len(v) > 0 {
		db = db.Where("id in (?)", v)
	}

	if v := filter.ProviderID; v > 0 {
		db = db.Where("provider_id = ?", v)
	}
	if v := filter.UserID; v > 0 {
		db = db.Where("user_id = ?", v)
	}
	if v := filter.UserIDs; len(v) > 0 {
		db = db.Where("user_id in (?)", v)
	}

	// 关键词检索本地用户（account / nickname 的包含）：命中列在 users 表而
	// binds 表没有，用 EXISTS 子查询；users 为软删表——原生 SQL 片段不走
	// gorm 软删过滤，显式补 deleted_at IS NULL；通配符经 EscapeLike 转义
	// （用户输入的 % 与 _ 按字面匹配，LIKE ESCAPE 三方言一致）
	if v := filter.Keyword; len(v) > 0 {
		like := "%" + database.EscapeLike(v) + "%"
		db = db.Where(
			"EXISTS (SELECT 1 FROM users u WHERE u.id = oidc_account_binds.user_id AND (u.account LIKE ? "+database.LikeEscapeClause+" OR u.nickname LIKE ? "+database.LikeEscapeClause+") AND u.deleted_at IS NULL)",
			like, like,
		)
	}

	return db
}

func (b *oidcAccountBind) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"id":         "id",
			"created_at": "created_at",
			"bind_at":    "bind_at",
		}),
		dbquery.WithDefaultSort("id"),
	)
}

func (b *oidcAccountBind) First(ctx context.Context, id uint) (*model.OIDCAccountBind, error) {
	if b.dao == nil {
		return nil, xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	return b.dao.First(ctx, id)
}

func (b *oidcAccountBind) FirstByProviderSubject(ctx context.Context, providerID uint, subject string) (*model.OIDCAccountBind, error) {
	if b.db == nil {
		return nil, xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	if providerID == 0 || len(subject) == 0 {
		return nil, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var record model.OIDCAccountBind
	if err := b.db.WithContext(ctx).
		Where("provider_id = ? AND subject = ?", providerID, subject).
		First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerror.NewXCode(xcode.DBRecordNotFound)
		}
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return &record, nil
}

func (b *oidcAccountBind) FirstByProviderUser(ctx context.Context, providerID uint, userID uint) (*model.OIDCAccountBind, error) {
	if b.db == nil {
		return nil, xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	if providerID == 0 || userID == 0 {
		return nil, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var record model.OIDCAccountBind
	if err := b.db.WithContext(ctx).
		Where("provider_id = ? AND user_id = ?", providerID, userID).
		First(&record).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, xerror.NewXCode(xcode.DBRecordNotFound)
		}
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return &record, nil
}

// ListByUser 用户全部绑定（按绑定先后 id ASC）。
func (b *oidcAccountBind) ListByUser(ctx context.Context, userID uint) ([]*model.OIDCAccountBind, error) {
	if b.db == nil {
		return nil, xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	if userID == 0 {
		return nil, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var records []*model.OIDCAccountBind
	if err := b.db.WithContext(ctx).
		Where("user_id = ?", userID).
		Order("id ASC").
		Find(&records).Error; err != nil {
		return nil, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return records, nil
}

func (b *oidcAccountBind) CountByUser(ctx context.Context, userID uint) (int64, error) {
	if b.db == nil {
		return 0, xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	if userID == 0 {
		return 0, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var count int64
	if err := b.db.WithContext(ctx).Model(model.OIDCAccountBind{}).
		Where("user_id = ?", userID).
		Count(&count).Error; err != nil {
		return 0, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return count, nil
}

func (b *oidcAccountBind) CountByProvider(ctx context.Context, providerID uint) (int64, error) {
	if b.db == nil {
		return 0, xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	if providerID == 0 {
		return 0, xerror.NewXCode(xcode.DBRequestParamError)
	}

	var count int64
	if err := b.db.WithContext(ctx).Model(model.OIDCAccountBind{}).
		Where("provider_id = ?", providerID).
		Count(&count).Error; err != nil {
		return 0, xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return count, nil
}

func (b *oidcAccountBind) Paginate(ctx context.Context, option dbquery.IQuery[filter.OIDCBind]) ([]*model.OIDCAccountBind, uint, error) {
	if b.searcher == nil {
		return nil, 0, xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	return b.searcher.Paginate(ctx, option)
}

// Create 绑定写入：先清软删撞键行再落新行（两条唯一索引均为全量唯一、不豁免
// 软删行——先清后插让解绑后的外部身份可重新绑定，三方言一致）。
func (b *oidcAccountBind) Create(ctx context.Context, record *model.OIDCAccountBind) error {
	if b.db == nil {
		return xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	if record == nil {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}
	return b.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := clearSoftDeletedBinds(tx, record); err != nil {
			return err
		}
		if err := tx.Create(record).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
		return nil
	})
}

func (b *oidcAccountBind) Save(ctx context.Context, record *model.OIDCAccountBind) error {
	if b.dao == nil {
		return xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	return b.dao.Save(ctx, record)
}

func (b *oidcAccountBind) Delete(ctx context.Context, id uint) (int64, error) {
	if b.dao == nil {
		return 0, xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	return b.dao.Delete(ctx, id)
}

// clearSoftDeletedBinds 清同 (provider_id, subject) / (provider_id, user_id) 的
// 软删撞键行（Unscoped 硬删死行，供先清后插的写入路径共用）。WHERE 外层括号
// 保证 OR 先分组再 AND 软删条件——漏括号会被 OR 吞掉 deleted_at 过滤，把活行
// 也硬删。
func clearSoftDeletedBinds(tx *gorm.DB, record *model.OIDCAccountBind) error {
	if err := tx.Unscoped().
		Where("((provider_id = ? AND subject = ?) OR (provider_id = ? AND user_id = ?)) AND deleted_at IS NOT NULL",
			record.ProviderID, record.Subject, record.ProviderID, record.UserID).
		Delete(&model.OIDCAccountBind{}).Error; err != nil {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return nil
}

// CreateUserAndBind 建号+绑定原子写（事务形态同 dao.user 的 Create）：
// 用户→统计→角色→绑定依次入 tx，任一步失败整事务回滚——自动建号撞
// oidc_account_binds 唯一索引时不遗留孤儿 users 行。
func (b *oidcAccountBind) CreateUserAndBind(ctx context.Context, user *model.User, stat *model.UserStat, genres []int8, bind *model.OIDCAccountBind) error {
	if b.db == nil {
		return xerror.New("account dao.oidcAccountBind: database connection " + DBName() + " unavailable")
	}
	if user == nil || user.ID > 0 || stat == nil || bind == nil || bind.ID > 0 || len(genres) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return b.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 创建用户
		if err := tx.Create(user).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写统计
		stat.UserID = user.ID
		if err := tx.Create(stat).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写角色
		roles := make([]*model.UserRole, 0)
		for _, genre := range genres {
			roles = append(roles, &model.UserRole{
				Genre:  uint8(genre),
				UserID: user.ID,
			})
		}
		if err := tx.Clauses(insertIgnore(tx)...).CreateInBatches(roles, 100).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写绑定（先清软删撞键行——同 Create 的先清后插）
		bind.UserID = user.ID
		if err := clearSoftDeletedBinds(tx, bind); err != nil {
			return err
		}
		if err := tx.Create(bind).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		return nil
	})
}
