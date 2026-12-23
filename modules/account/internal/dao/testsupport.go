package dao

// 测试专用支持（先例 registry.ResetForTest：非 _test 文件形态供跨包测试
// 调用，生产禁止调用）。

import (
	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"

	"server-api/internal/database"
	"server-api/internal/global"
	"server-api/modules/account/internal/model"
)

// SetupAccountTablesForTest account 全表自建 + vw_users 视图重建（幂等）。
// 进程隔离派生库为空库，「表已存在」的共享库假设不再成立——依赖数据库的
// 用例在 setup 之后调用（各包形态不一：有的在用例内建库，有的在 TestMain
// setup 后调一次）。
// 清单对齐模块 migrate.go，漂移即测试红自暴露。
func SetupAccountTablesForTest() {
	db, err := global.Database().Get("platform")
	if err != nil {
		return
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
		_ = database.AutoMigrateWithComment(db, table, comment)
	}
	// 登录链查 vw_users 视图（migrate.go 同款重建）
	_ = db.Exec("DROP VIEW IF EXISTS vw_users").Error
	_ = db.Exec("CREATE VIEW vw_users AS SELECT u.* FROM users AS u").Error
}

// RemoveUserByAccountForTest 按账号硬删测试用户及其角色、统计行（users /
// user_roles / user_stats 三表 Unscoped，含软删行）；账号不存在视为成功。
// 错误原样包装返回、不吞——清理失败要让调用它的用例失败。
func RemoveUserByAccountForTest(account string) error {
	db, err := global.Database().Get(DBName())
	if err != nil {
		return err
	}

	var ids []uint
	if err := db.Unscoped().Model(&model.User{}).
		Where("account = ?", account).Pluck("id", &ids).Error; err != nil {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	if len(ids) == 0 {
		return nil
	}

	if err := db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserRole{}).Error; err != nil {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	if err := db.Unscoped().Where("user_id IN ?", ids).Delete(&model.UserStat{}).Error; err != nil {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}
	if err := db.Unscoped().Where("id IN ?", ids).Delete(&model.User{}).Error; err != nil {
		return xerror.WrapWithXCode(err, xcode.DBFailed)
	}

	return nil
}
