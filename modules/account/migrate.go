package account

import (
	"context"
	"fmt"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/modules/account/internal/model"
)

// registerMigration 登记模块迁移：表所有权归模块（ 分布式迁移），
// 操作模型即 DDL 权威（迁移侧副本已废除，单一定义）。
// OIDC 两表随基线建、与 [modules.account.oidc].enabled 无关。
func registerMigration() {
	registry.RegisterMigration(migrate)
}

// migrate AutoMigrate 本模块全部表 + 重建 vw_users 视图（幂等）。
func migrate(ctx context.Context) error {
	db, err := global.Database().Get(dbName())
	if err != nil {
		return fmt.Errorf("account migrate: get db failed: %w", err)
	}

	tables := map[any]string{
		&model.User{}:            "用户表",
		&model.UserStat{}:        "用户统计",
		&model.UserRole{}:        "用户角色",
		&model.UserLoginLog{}:    "用户登录日志",
		&model.UserWechat{}:      "微信绑定",
		&model.UserAlipay{}:      "支付宝绑定",
		&model.OpenAPP{}:         "Open APP",
		&model.OIDCProvider{}:    "OIDC 身份源配置",
		&model.OIDCAccountBind{}: "OIDC 账号绑定",
	}
	for table, comment := range tables {
		if err := database.AutoMigrateWithComment(db, table, comment); err != nil {
			return fmt.Errorf("account migrate %T failed: %w", table, err)
		}
	}

	// 遗留索引清理（幂等）：user_roles
	// 曾用两个单列 uniqueIndex（每角色全系统仅一用户、INSERT IGNORE 静默丢行），
	// 组合索引 uk_genre_user 建好后删除遗留单列索引；新库无此索引，跳过。
	// idx_user_roles_user_id 不在清理清单——它现在是模型声明的按用户列普通索引
	//（自动命名与遗留索引同名，列入清单会在每次启动时把刚建好的索引删掉）。
	for _, legacy := range []string{"idx_user_roles_genre"} {
		if db.Migrator().HasIndex(&model.UserRole{}, legacy) {
			if err := db.Migrator().DropIndex(&model.UserRole{}, legacy); err != nil {
				return fmt.Errorf("account migrate drop legacy index %s failed: %w", legacy, err)
			}
		}
	}

	// 视图（重建保证幂等）
	if err := db.WithContext(ctx).Exec("DROP VIEW IF EXISTS vw_users").Error; err != nil {
		return fmt.Errorf("account migrate drop view failed: %w", err)
	}
	if err := db.WithContext(ctx).Exec(
		"CREATE VIEW vw_users AS SELECT u.* FROM users AS u").Error; err != nil {
		return fmt.Errorf("account migrate create view failed: %w", err)
	}

	return nil
}
