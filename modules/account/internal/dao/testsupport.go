package dao

// 测试专用建表支持（先例 registry.ResetForTest：非 _test 文件形态供跨包
// TestMain 调用，生产禁止调用）。

import (
	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/account/internal/model"
)

// SetupAccountTablesForTest account 全表自建 + vw_users 视图重建（幂等）。
// 进程隔离派生库为空库，「表已存在」的共享库假设不再成立——重档测试包
// TestMain 在 setup 后调用一次。清单对齐模块 migrate.go，漂移即测试红
// 自暴露。
func SetupAccountTablesForTest() {
	db, err := global.Database().Get("platform")
	if err != nil {
		return
	}
	tables := map[any]string{
		&model.User{}:         "用户表",
		&model.UserStat{}:     "用户统计",
		&model.UserRole{}:     "用户角色",
		&model.UserLoginLog{}: "用户登录日志",
		&model.UserWechat{}:   "微信绑定",
		&model.UserAlipay{}:   "支付宝绑定",
		&model.OpenAPP{}:      "Open APP",
	}
	for table, comment := range tables {
		_ = database.AutoMigrateWithComment(db, table, comment)
	}
	// 登录链查 vw_users 视图（migrate.go 同款重建）
	_ = db.Exec("DROP VIEW IF EXISTS vw_users").Error
	_ = db.Exec("CREATE VIEW vw_users AS SELECT u.* FROM users AS u").Error
}
