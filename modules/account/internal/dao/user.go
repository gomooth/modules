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
	Update(ctx context.Context, record *model.User, genres []int8) error
	CreateAndBindThirdUser(ctx context.Context, genres []int8, record *model.User, stat *model.UserStat, thirdUserID uint) error
	Save(ctx context.Context, record *model.User) error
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

func (u *user) Update(ctx context.Context, record *model.User, genres []int8) error {
	if record.ID == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}
	// 空角色列表拒绝：Update 事务是「全删 + 插新集」，空切片直通即
	// 静默清空该用户全部角色——与 Create 同口径
	if len(genres) == 0 {
		return xerror.NewXCode(xcode.DBRequestParamError)
	}

	return u.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Save(record).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		// 清空角色
		if err := tx.Model(model.UserRole{}).Unscoped().
			Where("user_id = ?", record.ID).Delete(&model.UserRole{}).Error; err != nil {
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
		if err := tx.CreateInBatches(roles, 100).Error; err != nil {
			return xerror.WrapWithXCode(err, xcode.DBFailed)
		}

		return nil
	})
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

func (u *user) Save(ctx context.Context, record *model.User) error {
	if record.ID == 0 {
		return xerror.NewXCode(xcode.DBRecordNotFound)
	}

	if err := u.db.WithContext(ctx).Save(record).Error; nil != err {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	return nil
}
