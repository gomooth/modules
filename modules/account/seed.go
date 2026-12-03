package account

import (
	"log/slog"

	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/account/internal/model"
)

// SeedAdmin 初始化超级管理员账号。
// 仅在账号非空且密码不少于 6 位时执行；通过 FirstOrCreate 保证幂等，
// 重复启动不重复创建、不覆盖已有密码。
// 由装配清单经 registry.BootHook 挂载（模块自治的启动职责）。
func SeedAdmin(account, password string) error {
	if len(account) == 0 || len(password) < 6 {
		return nil
	}

	db, err := global.Database().Get(dbName())
	if err != nil {
		return err
	}

	return seedAdmin(db, account, password)
}

// seedAdmin 自举本体：对给定连接建管理员用户与角色行（表须已存在，建表归迁移）。
// 用户行按固定主键 1 定位；角色行按 (user_id, genre) 唯一键定位——角色行主键
// 不固定（管理端改动角色集会删后重插，存量库的主键也可能已不是 1），按固定
// 主键查不到即重插会撞唯一索引、启动失败。
func seedAdmin(db *gorm.DB, account, password string) error {
	pwd, err := userutil.Sum(password)
	if err != nil {
		return xerror.Wrap(err, "make admin password failed")
	}

	genre := uint8(RoleSuper)

	// 管理员用户
	admin := &model.User{
		Account:      account,
		CheckedGenre: genre,
		Nickname:     "boss",
		Password:     pwd,
		State:        1,
	}
	admin.ID = 1
	if err := db.FirstOrCreate(admin).Error; err != nil {
		return xerror.Wrap(err, "seed admin user failed（关闭自动迁移的部署请先手工建表）")
	}
	// 显式主键的写入不推进自增序列，种子落库后对齐，后续不带主键的用户插入不再撞主键（PostgreSQL 生效）
	if err := database.AlignSequence(db, &model.User{}); err != nil {
		return xerror.Wrap(err, "seed admin user failed（自增序列对齐失败）")
	}
	// ID=1 被其他账号占用：FirstOrCreate 按主键命中即视为已存在，配置的
	// 管理员从未创建——显式告警（静默无操作会吞掉配置漂移，仅日志可循）
	if admin.Account != account {
		slog.Warn("seed admin: id=1 occupied by other account, configured admin not created",
			"configured", account, "occupied_by", admin.Account,
			"hint", "处置办法见 rbac 模块文档")
	}

	// 管理员角色
	if err := db.Where(model.UserRole{UserID: 1, Genre: genre}).
		FirstOrCreate(&model.UserRole{UserID: 1, Genre: genre}).Error; err != nil {
		return xerror.Wrap(err, "seed admin role failed（关闭自动迁移的部署请先手工建表）")
	}

	return nil
}
