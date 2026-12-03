package account

import (
	"log/slog"

	"github.com/gomooth/utils/userutil"
	"github.com/gomooth/xerror"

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
		return xerror.Wrap(err, "seed admin user failed")
	}
	// ID=1 被其他账号占用：FirstOrCreate 按主键命中即视为已存在，配置的
	// 管理员从未创建——显式告警（静默无操作会吞掉配置漂移，仅日志可循）
	if admin.Account != account {
		slog.Warn("seed admin: id=1 occupied by other account, configured admin not created",
			"configured", account, "occupied_by", admin.Account)
	}

	// 管理员角色
	role := &model.UserRole{
		UserID: 1,
		Genre:  genre,
	}
	role.ID = 1
	if err := db.FirstOrCreate(role).Error; err != nil {
		return xerror.Wrap(err, "seed admin role failed")
	}

	return nil
}
