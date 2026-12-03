package dao

import (
	"context"
	"errors"
	"time"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/model"
)

type user struct {
	db *gorm.DB
}

type IUser interface {
	Create(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat) error
	Update(ctx context.Context, id uint, changes UserChanges, genres []int8) error
	CreateAndBindThirdUser(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat, thirdUserID uint) error
	UpdateLoginAudit(ctx context.Context, id uint, at time.Time, ip string) error
	UpdatePassword(ctx context.Context, id uint, password string) error
}

// UserChanges 修改用户的按列变更集；Password 为空表示不改密。
type UserChanges struct {
	Account, Nickname, AvatarURL string
	State                        int8
	CheckedGenre                 uint8
	Password                     string
}

func NewUser() IUser {
	db, _ := global.Database().Get(DBName())
	return &user{
		db: db,
	}
}

// insertIgnore 按 dialector 返回「重复行静默忽略」插入子句
// （mysql=INSERT IGNORE / sqlite=INSERT OR IGNORE / postgres=ON CONFLICT DO NOTHING）。
func insertIgnore(db *gorm.DB) []clause.Expression {
	switch db.Dialector.Name() {
	case "sqlite":
		return []clause.Expression{clause.Insert{Modifier: "OR IGNORE"}}
	case "postgres":
		return []clause.Expression{clause.OnConflict{DoNothing: true}}
	default: // mysql
		return []clause.Expression{clause.Insert{Modifier: "IGNORE"}}
	}
}

func (u *user) Create(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat) error {
	if record.ID > 0 || len(genres) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 创建用户
		if err := tx.Create(record).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写统计
		stat.UserID = record.ID
		if err := tx.Create(stat).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写角色
		roles := make([]*model.UserRole, 0)
		for _, genre := range genres {
			roles = append(roles, &model.UserRole{
				Genre:  uint8(genre),
				UserID: record.ID,
			})
		}
		if err := tx.Clauses(insertIgnore(tx)...).CreateInBatches(roles, 100).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		return nil
	})
}

func (u *user) Update(ctx context.Context, id uint, changes UserChanges, genres []int8) error {
	if id == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}
	// 空角色列表拒绝：角色按差集同步，空切片直通即静默清空该用户全部
	// 角色——与 Create 同口径（syncUserRoles 内同口径兜底）
	if len(genres) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 按列更新只写资料列：登录审计列、创建时间等不在变更集内的列原样保留。
		// updated_at 不手写——gorm 对 map 更新自动维护该列。
		columns := map[string]any{
			"account":       changes.Account,
			"nickname":      changes.Nickname,
			"avatar_url":    changes.AvatarURL,
			"state":         changes.State,
			"checked_genre": changes.CheckedGenre,
		}
		if len(changes.Password) > 0 {
			columns["password"] = changes.Password
		}
		if err := tx.Model(&model.User{}).Where("id = ?", id).Updates(columns).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		return syncUserRoles(tx, id, genres)
	})
}

// syncUserRoles 按目标角色集差集同步用户的角色行：未软删且角色在目标集内的
// 既有绑定保留（主键不变）；软删的与目标集之外的行按主键硬删；目标集里
// 缺少的插入。genres 去重后为空即拒绝（直通即清空该用户全部角色）。
func syncUserRoles(tx *gorm.DB, userID uint, genres []int8) error {
	wanted := make(map[uint8]struct{}, len(genres))
	for _, genre := range genres {
		wanted[uint8(genre)] = struct{}{}
	}
	if len(wanted) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	var rows []model.UserRole
	if err := tx.Unscoped().Where("user_id = ?", userID).Find(&rows).Error; err != nil {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}

	// 先删后插：软删行与待插行共用 (genre, user_id) 唯一键，顺序反了会撞唯一索引
	staleIDs := make([]uint, 0, len(rows))
	for _, row := range rows {
		if _, ok := wanted[row.Genre]; ok && !row.DeletedAt.Valid {
			delete(wanted, row.Genre) // 既有有效绑定：保留，主键不变
			continue
		}
		staleIDs = append(staleIDs, row.ID)
	}
	if len(staleIDs) > 0 {
		if err := tx.Unscoped().Where("id IN ?", staleIDs).Delete(&model.UserRole{}).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
	}

	if len(wanted) > 0 {
		roles := make([]*model.UserRole, 0, len(wanted))
		for genre := range wanted {
			roles = append(roles, &model.UserRole{
				Genre:  genre,
				UserID: userID,
			})
		}
		if err := tx.CreateInBatches(roles, 100).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}
	}

	return nil
}

func (u *user) CreateAndBindThirdUser(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat, thirdUserID uint) error {
	if record.ID > 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		// 查找已有记录（含软删除）：若 account 曾被软删除则恢复，否则新建
		var existing model.User
		err := tx.Unscoped().Where("account = ?", record.Account).First(&existing).Error
		if err == nil {
			record.ID = existing.ID
			record.CreatedAt = existing.CreatedAt
			if err := tx.Unscoped().Model(&model.User{}).
				Where("id = ?", existing.ID).
				Updates(map[string]any{
					"nickname":   record.Nickname,
					"password":   record.Password,
					"deleted_at": nil, // 清空删除状态
				}).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		} else if errors.Is(err, gorm.ErrRecordNotFound) {
			if err := tx.Create(record).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		} else {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写统计
		stat.UserID = record.ID
		if err := tx.Where("user_id = ?", record.ID).FirstOrCreate(stat).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 写角色
		roles := make([]*model.UserRole, 0)
		for _, genre := range genres {
			roles = append(roles, &model.UserRole{
				Genre:  uint8(genre),
				UserID: record.ID,
			})
		}
		if err := tx.Clauses(insertIgnore(tx)...).
			CreateInBatches(roles, 100).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 绑定第三方用户
		switch stat.FromPlatformID {
		case attr.UserFromPlatformAccount:
			// skip
		case attr.UserFromPlatformWechat:
			if err := tx.Model(model.UserWechat{}).
				Where("id = ?", thirdUserID).
				Updates(map[string]any{
					"user_id": record.ID,
					"bind_at": time.Now(),
				}).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		case attr.UserFromPlatformAlipay:
			if err := tx.Model(model.UserAlipay{}).
				Where("id = ?", thirdUserID).
				Updates(map[string]any{
					"user_id": record.ID,
					"bind_at": time.Now(),
				}).Error; err != nil {
				return xerror.WrapWithXCode(err, xcode.DBFailed)
			}
		default:
			return xerror.New("not support user from platform")
		}

		return nil
	})
}

// UpdateLoginAudit 只写审计列（最后登录时间与 IP）——登录入口读出的整行快照
// 不回写，窗口内的封禁/改密不会被旧值覆盖。
func (u *user) UpdateLoginAudit(ctx context.Context, id uint, at time.Time, ip string) error {
	if id == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}

	if err := u.db.WithContext(ctx).Model(&model.User{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"last_login_at": at,
			"last_login_ip": ip,
		}).Error; nil != err {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return nil
}

// UpdatePassword 只写密码列——改密入口读出的整行快照不回写。
func (u *user) UpdatePassword(ctx context.Context, id uint, password string) error {
	if id == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}
	if len(password) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	if err := u.db.WithContext(ctx).Model(&model.User{}).
		Where("id = ?", id).
		Updates(map[string]any{
			"password": password,
		}).Error; nil != err {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return nil
}
