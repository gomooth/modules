package dao

import (
	"context"

	"server-api/internal/global"
	"server-api/modules/account/internal/model"
)

// briefUsers 按 ID 批量取用户（含角色关联）——facade 只读支撑查询。
func BriefUsers(ctx context.Context, ids []uint) ([]model.User, error) {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return nil, err
	}

	var users []model.User
	if err := db.WithContext(ctx).Preload("UserRoles").
		Where("id IN ?", ids).Find(&users).Error; err != nil {
		return nil, err
	}
	return users, nil
}

// userHasGenre 判断用户是否持有指定角色 genre 之一。
func UserHasGenre(ctx context.Context, userID uint, genres []uint8) (bool, error) {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return false, err
	}

	var cnt int64
	if err := db.WithContext(ctx).Model(&model.UserRole{}).
		Where("user_id = ?", userID).
		Where("genre IN (?)", genres).
		Count(&cnt).Error; err != nil {
		return false, err
	}
	return cnt > 0, nil
}
