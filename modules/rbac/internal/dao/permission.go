package dao

import (
	"context"
	"fmt"
	"time"

	"github.com/gomooth/framework/dbquery"
	"github.com/gomooth/framework/dbrepo"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/modules/rbac/internal/attr"
	"server-api/modules/rbac/internal/filter"
	"server-api/modules/rbac/internal/model"
)

// IPermission 权限点数据访问（标准 dbrepo 组合+用户权限集 join+sync 定位）。
type IPermission interface {
	First(ctx context.Context, id uint) (*model.Permission, error)
	FirstByAPIPoint(ctx context.Context, method, path string) (*model.Permission, error)
	Create(ctx context.Context, p *model.Permission) error
	Update(ctx context.Context, id uint, p *model.Permission, fields ...string) error
	Delete(ctx context.Context, id uint) (int64, error)
	Paginate(ctx context.Context, option dbquery.IQuery[filter.Permission]) ([]*model.Permission, uint, error)
	PermissionsOfUser(ctx context.Context, userID uint) ([]model.Permission, error)
	// ListByIDs 按 id 集批量查询。
	ListByIDs(ctx context.Context, ids []uint) ([]model.Permission, error)
	// ConvergeDuplicateAPIPoints 存量重复权限点收敛（同 (method, path, type)
	// 组内保留最小 id）：迁移绑定后软删多余行，返回（收敛行数, 迁移绑定数）。
	ConvergeDuplicateAPIPoints(ctx context.Context) (int64, int64, error)
}

type permission struct {
	db       *gorm.DB
	dao      dbrepo.IDAO[model.Permission]
	searcher dbrepo.ISearcher[model.Permission, filter.Permission]
}

// NewPermission 权限点访问工厂。
func NewPermission() IPermission {
	result := &permission{}
	db, _ := global.Database().Get(DBName())
	d, _ := dbrepo.NewDAO[model.Permission](db)
	s, _ := dbrepo.NewSearcher[model.Permission, filter.Permission](db,
		dbrepo.WithFilterTransfer[model.Permission, filter.Permission](result.buildFilter),
		dbrepo.WithSortMapping[model.Permission, filter.Permission](result.getSortMapping()),
	)
	result.db, result.dao, result.searcher = db, d, s
	return result
}

func (u *permission) First(ctx context.Context, id uint) (*model.Permission, error) {
	p, err := u.dao.First(ctx, id)
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return p, nil
}

// FirstByAPIPoint 按 method+path 定位 API 权限点（sync 命令 upsert 依据）：
// 不存在返回 (nil, nil)（正常新建分支），真实读错误（连接失败等）原样上抛
// ——调用方据此中止而非吞错新建。
func (u *permission) FirstByAPIPoint(ctx context.Context, method, path string) (*model.Permission, error) {
	var p model.Permission
	err := u.db.WithContext(ctx).
		Where("method = ? AND path = ? AND type = ?", method, path, attr.PermissionTypeAPI).
		First(&p).Error
	if isRecordNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return &p, nil
}

func (u *permission) Create(ctx context.Context, p *model.Permission) error {
	if err := u.dao.Create(ctx, p); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *permission) Update(ctx context.Context, id uint, p *model.Permission, fields ...string) error {
	if err := u.dao.Update(ctx, id, p, fields...); err != nil {
		return wrapDBErr(err)
	}
	return nil
}

func (u *permission) Delete(ctx context.Context, id uint) (int64, error) {
	rows, err := u.dao.Delete(ctx, id)
	if err != nil {
		return 0, wrapDBErr(err)
	}
	return rows, nil
}

func (u *permission) Paginate(ctx context.Context, option dbquery.IQuery[filter.Permission]) ([]*model.Permission, uint, error) {
	list, total, err := u.searcher.Paginate(ctx, option)
	if err != nil {
		return nil, 0, wrapDBErr(err)
	}
	return list, total, nil
}

// PermissionsOfUser 用户的启用权限点集（经角色 join；停用角色/权限点不参与授权；
// perm2 多角色共享经 DISTINCT 去重）。
func (u *permission) PermissionsOfUser(ctx context.Context, userID uint) ([]model.Permission, error) {
	var perms []model.Permission
	err := u.db.WithContext(ctx).
		Model(&model.Permission{}).
		Distinct().
		Joins("JOIN role_permissions rp ON rp.permission_id = permissions.id AND rp.deleted_at IS NULL").
		Joins("JOIN rbac_user_roles rur ON rur.role_id = rp.role_id AND rur.deleted_at IS NULL").
		Joins("JOIN roles r ON r.id = rur.role_id AND r.state = 1 AND r.deleted_at IS NULL").
		Where("rur.user_id = ? AND permissions.state = 1", userID).
		Find(&perms).Error
	if err != nil {
		return nil, wrapDBErr(err)
	}
	return perms, nil
}

func (u *permission) buildFilter(f *filter.Permission, db *gorm.DB) *gorm.DB {
	if db == nil {
		db = u.db.Model(&model.Permission{})
	}
	if v := f.Type; v != nil {
		db = db.Where("type = ?", *v)
	}
	if v := f.Method; len(v) > 0 {
		db = db.Where("method = ?", v)
	}
	if v := f.PathLike; len(v) > 0 {
		db = db.Where("path like ?", "%"+v+"%")
	}
	if v := f.State; v != nil {
		db = db.Where("state = ?", *v)
	}
	return db
}

func (u *permission) getSortMapping() *dbquery.SortMapping {
	return dbquery.NewSortMapping(
		dbquery.WithSortKeyMap(map[string]string{
			"created_at": "created_at",
			"path":       "path",
		}),
		dbquery.WithDefaultSort("created_at"),
	)
}

// ConvergeDuplicateAPIPoints 存量重复权限点收敛：仅 API 类型权限点按
// (method, path) 分组，组内保留最小 id；指向多余行的角色绑定先迁移改指保留行（保留行上
// 同角色已有活绑定则去重软删；保留行上仅有该角色已软删绑定时先复活再迁
// （DB 唯一键不区分软删），再软删多余行。迁移先于软删：绑在较大 id 上的
// 角色不得因收敛静默失去权限点。
func (u *permission) ConvergeDuplicateAPIPoints(ctx context.Context) (int64, int64, error) {
	var rows []model.Permission
	if err := u.db.WithContext(ctx).
		Select("id", "method", "path", "type").
		Where("type = ?", attr.PermissionTypeAPI).
		Order("id ASC").
		Find(&rows).Error; err != nil {
		return 0, 0, wrapDBErr(err)
	}

	type group struct {
		keep   uint
		extras []uint
	}
	groups := map[string]*group{}
	var order []string
	for _, r := range rows {
		key := fmt.Sprintf("%d|%s|%s", r.Type, r.Method, r.Path)
		g, ok := groups[key]
		if !ok {
			groups[key] = &group{keep: r.ID}
			order = append(order, key)
			continue
		}
		g.extras = append(g.extras, r.ID)
	}

	var merged, moved int64
	now := time.Now()
	err := u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		merged, moved = 0, 0
		for _, key := range order {
			g := groups[key]
			if len(g.extras) == 0 {
				continue
			}
			for _, extra := range g.extras {
				// ① 复活迁移：保留行上该角色的绑定已软删（DB 唯一键仍占用）
				// 时，先复活该行再计入迁移——直接改指会撞 uk_role_permission，
				// 角色会两头落空
				res := tx.Exec(
					"UPDATE role_permissions SET deleted_at = NULL, updated_at = ? "+
						"WHERE permission_id = ? AND deleted_at IS NOT NULL "+
						"AND role_id IN (SELECT role_id FROM (SELECT role_id FROM role_permissions WHERE permission_id = ? AND deleted_at IS NULL) dup)",
					now, g.keep, extra,
				)
				if res.Error != nil {
					return res.Error
				}
				moved += res.RowsAffected

				// ② 与保留行同角色（活绑定）的去重绑定软删
				if err := tx.Exec(
					"UPDATE role_permissions SET deleted_at = ? "+
						"WHERE permission_id = ? AND deleted_at IS NULL "+
						"AND role_id IN (SELECT role_id FROM (SELECT role_id FROM role_permissions WHERE permission_id = ? AND deleted_at IS NULL) dup)",
					now, extra, g.keep,
				).Error; err != nil {
					return err
				}

				// ③ 其余活绑定改指保留行
				res = tx.Exec(
					"UPDATE role_permissions SET permission_id = ?, updated_at = ? "+
						"WHERE permission_id = ? AND deleted_at IS NULL",
					g.keep, now, extra,
				)
				if res.Error != nil {
					return res.Error
				}
				moved += res.RowsAffected
			}
			if err := tx.Delete(&model.Permission{}, g.extras).Error; err != nil {
				return err
			}
			merged += int64(len(g.extras))
		}
		return nil
	})
	if err != nil {
		return 0, 0, wrapDBErr(err)
	}
	return merged, moved, nil
}

// ListByIDs 按 id 集批量查询（空集返回空）。
func (u *permission) ListByIDs(ctx context.Context, ids []uint) ([]model.Permission, error) {
	if len(ids) == 0 {
		return []model.Permission{}, nil
	}
	var perms []model.Permission
	if err := u.db.WithContext(ctx).Where("id IN ?", ids).Find(&perms).Error; err != nil {
		return nil, wrapDBErr(err)
	}
	return perms, nil
}
