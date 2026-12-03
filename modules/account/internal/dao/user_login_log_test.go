package dao

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/model"
)

// TestUserLoginLogFirstByUser 验证 NewUserLoginLog 构造后 FirstByUser 可
// 正常查询（不 panic）。历史缺陷同款防线：构造曾漏赋 db 字段，首个查询
// 调用即 nil panic（对照 NewOpenAPP 先例）。
func TestUserLoginLogFirstByUser(t *testing.T) {
	ctx := context.Background()
	account := "loginlog-dao-test"

	db, err := global.Database().Get(DBName())
	require.NoError(t, err)
	db.Unscoped().Where("account = ?", account).Delete(&model.User{})

	u := &model.User{Account: account, Nickname: "日志查询", Password: "x", State: 1}
	require.NoError(t, db.Create(u).Error)
	t.Cleanup(func() {
		db.Unscoped().Where("user_id = ?", u.ID).Delete(&model.UserLoginLog{})
		db.Unscoped().Where("account = ?", account).Delete(&model.User{})
	})

	log := &model.UserLoginLog{UserID: u.ID, IP: "127.0.0.1", UserAgent: "test"}
	require.NoError(t, db.Create(log).Error)

	record, err := NewUserLoginLog().FirstByUser(ctx, u.ID)
	require.NoError(t, err)
	require.NotNil(t, record)
	assert.Equal(t, u.ID, record.UserID, "应取回播种的登录日志行")

	_, err = NewUserLoginLog().FirstByUser(ctx, 999999999)
	assert.Error(t, err, "不存在的用户应返回错误（非 panic）")
}
