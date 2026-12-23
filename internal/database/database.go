package database

import (
	"errors"
	"fmt"
	"sync"

	"github.com/gomooth/framework/dbmanager"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"
)

// 连接注册表。Get/List 与 Register/Unregister/CloseAll 并发访问由 RWMutex 保护
// （/readyz 的 List/Get 与 Release 的 CloseAll 并发不再触发
// "concurrent map read and map write"）。
var (
	mu  sync.RWMutex
	dbs = make(map[string]*gorm.DB)
)

// ErrDuplicateRegistration 连接名重复注册（配置内同名、或进程内重复
// 初始化）——哨兵供 errors.Is 精确判定（勿再字符串匹配错误文案）。
var ErrDuplicateRegistration = errors.New("database duplicate registration")

// Register 注册数据库连接（连接名唯一）。
func Register(name string, dbc *gorm.DB) error {
	if len(name) == 0 || dbc == nil {
		return xerror.New("database register params error")
	}

	mu.Lock()
	defer mu.Unlock()
	if _, ok := dbs[name]; ok {
		return fmt.Errorf("%s: %w", name, ErrDuplicateRegistration)
	}
	dbs[name] = dbc
	return nil
}

// Get 取已注册连接；未注册返回 error。
func Get(name string) (*gorm.DB, error) {
	mu.RLock()
	defer mu.RUnlock()
	c, ok := dbs[name]
	if !ok {
		return nil, xerror.New(fmt.Sprintf("%s database not registered", name))
	}
	return c, nil
}

// Unregister 注销连接。
func Unregister(name string) error {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := dbs[name]; !ok {
		return xerror.New(fmt.Sprintf("%s database not registered", name))
	}
	delete(dbs, name)
	return nil
}

// List 返回所有已注册的数据库连接名。
func List() []string {
	mu.RLock()
	defer mu.RUnlock()
	names := make([]string, 0, len(dbs))
	for name := range dbs {
		names = append(names, name)
	}
	return names
}

// CloseAll 关闭并清空全部连接（幂等）。
func CloseAll() error {
	mu.Lock()
	defer mu.Unlock()
	var errs []error
	for name, dbc := range dbs {
		if sqlDB, err := dbc.DB(); err == nil {
			if err := sqlDB.Close(); err != nil {
				errs = append(errs, xerror.Wrap(err, fmt.Sprintf("close %s database failed", name)))
			}
		}
		delete(dbs, name)
	}
	if len(errs) > 0 {
		// 聚合全部连接关闭错误（只回首条会静默丢弃其余失败连接的排障线索）
		return errors.Join(errs...)
	}
	return nil
}

// Database 返回 dbmanager.IDatabaseManager 适配器，兼容既有调用方
// （global.Database() 门面及迁移链路以接口传参）。
func Database() dbmanager.IDatabaseManager { return manager{} }

type manager struct{}

var _ dbmanager.IDatabaseManager = manager{}

func (manager) Register(name string, dbc *gorm.DB) error { return Register(name, dbc) }
func (manager) Get(name string) (*gorm.DB, error)        { return Get(name) }
func (manager) Unregister(name string) error             { return Unregister(name) }
func (manager) List() []string                           { return List() }
func (manager) CloseAll() error                          { return CloseAll() }

// AutoMigrateWithComment 按方言落表注释与时间列补丁：MySQL 建表语句带
// COMMENT 表选项 + 时间列 DDL 补丁；PostgreSQL 建表后 COMMENT ON TABLE +
// 自增序列对齐 + updated_at 触发器，列注释由驱动原生发出；其余驱动只建表。
// 三种数据库统一把空表的自增起点抬到 2（id 1 保留给种子管理员；非空表不动，
// 存量库 id 1 被占用的告警由种子链路负责）。
// 迁移期禁用关联外键创建（模板规则：禁止外键约束，引用外部表 id 做软约束）——
// 模型 has-many tag 不再让迁移器生成 FOREIGN KEY；连接层 Config 由共享包
// dbutil 构造、未暴露该开关，故在统一迁移入口复制实例覆盖（只影响迁移会话）。
func AutoMigrateWithComment(db *gorm.DB, model any, comment string) error {
	mdb := withMigrating(db)
	switch dialectName(mdb) {
	case "mysql":
		if err := mdb.Set("gorm:table_options", fmt.Sprintf("COMMENT='%s'", comment)).AutoMigrate(model); err != nil {
			return err
		}
		if err := reserveAutoIncrementMySQL(mdb, model); err != nil {
			return err
		}
	case "postgres":
		if err := mdb.AutoMigrate(model); err != nil {
			return err
		}
		if err := commentTablePostgreSQL(mdb, model, comment); err != nil {
			return err
		}
		if err := alignSequencePostgreSQL(mdb, model); err != nil {
			return err
		}
	default:
		if err := mdb.AutoMigrate(model); err != nil {
			return err
		}
		if dialectName(mdb) == "sqlite" {
			if err := reserveAutoIncrementSQLite(mdb, model); err != nil {
				return err
			}
		}
	}
	return patchTimeColumns(mdb, model)
}

// patchTimeColumns 时间列的驱动差异补丁分派：按 DB 系拆文件管理——
// MySQL 系在 migrate_mysql.go；PostgreSQL 系在 migrate_pg.go；
// 未适配驱动跳过（gorm 应用层对 UpdatedAt 的自动维护跨驱动恒生效，
// DDL 层补丁为非 gorm 写入与 gorm 跳过 updated_at 的写法兜底）。
func patchTimeColumns(db *gorm.DB, model any) error {
	switch dialectName(db) {
	case "mysql":
		return patchTimeColumnsMySQL(db, model)
	case "postgres":
		return patchTimeColumnsPostgreSQL(db, model)
	default:
		return nil
	}
}

// dialectName 安全读取连接的方言名（db 或 Dialector 为 nil 时返回空串）。
func dialectName(db *gorm.DB) string {
	if db == nil || db.Dialector == nil {
		return ""
	}
	return db.Name()
}

// AlignSequence 方言感知的自增主键序列对齐入口：PostgreSQL 上把自增主键序列
// 对齐到「当前最大 id + 1」（空表复位到 2，id 1 保留），MySQL/sqlite 等其余方言无操作。
// 供显式主键写入方（如种子数据落库）在写入后调用，防止后续自增插入撞主键。
func AlignSequence(db *gorm.DB, model any) error {
	if dialectName(db) != "postgres" {
		return nil
	}
	return alignSequencePostgreSQL(db, model)
}

// withMigrating 复制 db 实例并开启迁移期开关（不改动原实例的共享 Config）。
func withMigrating(db *gorm.DB) *gorm.DB {
	cfg := *db.Config
	cfg.DisableForeignKeyConstraintWhenMigrating = true
	mdb := *db
	mdb.Config = &cfg
	return &mdb
}
