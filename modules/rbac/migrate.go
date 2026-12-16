package rbac

import (
	"context"
	"fmt"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/internal/registry"

	"server-api/modules/rbac/internal/dao"
	"server-api/modules/rbac/internal/model"
)

// registerMigration 登记模块迁移：表所有权归模块（ 分布式迁移），
// 操作模型即 DDL 权威；迁移禁建外键，索引一律 gorm 自动命名。
func registerMigration() {
	registry.RegisterMigration(migrate)
}

// migrate AutoMigrate 本模块全部表（幂等）。
func migrate(ctx context.Context) error {
	db, err := global.Database().Get(dao.DBName())
	if err != nil {
		return fmt.Errorf("rbac migrate: get db failed: %w", err)
	}

	tables := map[any]string{
		// NOTE: 新表在此登记（模型声明在 internal/model 后追加）
		&model.Role{}:               "角色表（数据驱动角色，授权真相归 RBAC）",
		&model.Permission{}:         "权限点表（API 点=method+path，type 可扩）",
		&model.RolePermission{}:     "角色-权限关联",
		&model.RbacUserRole{}:       "用户-角色绑定（异名消歧：account 的 user_roles 已占用）",
		&model.RbacUserPermission{}: "用户-权限点直授（标准外扩展：与角色授权取并集）",
		&model.Menu{}:               "菜单树（前端动态路由数据源）",
		&model.RoleMenu{}:           "角色-菜单绑定",
		&model.Department{}:         "部门树（邻接表）",
		&model.UserDepartment{}:     "用户-部门绑定（一人多部门）",
		&model.RoleDepartment{}:     "角色自定义部门集（scope 策略配套）",
	}
	// 旧名索引退役：权限点唯一索引改名（idx_api_point → idx_permissions_method_path）
	// 后，gorm AutoMigrate 只建新不删旧——改名前的装机库须显式摘除旧索引，
	// 否则同名旧索引与新索引并存；新装机库无旧索引，此步为幂等空操作。
	if db.Migrator().HasIndex(&model.Permission{}, "idx_api_point") {
		if err := db.Migrator().DropIndex(&model.Permission{}, "idx_api_point"); err != nil {
			return fmt.Errorf("rbac migrate: drop legacy permission index failed: %w", err)
		}
	}
	for table, comment := range tables {
		if err := database.AutoMigrateWithComment(db, table, comment); err != nil {
			return fmt.Errorf("rbac migrate %T failed: %w", table, err)
		}
	}
	return nil
}
