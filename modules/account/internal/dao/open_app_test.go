package dao

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/account/internal/attr"
	"server-api/modules/account/internal/model"
)

// TestOpenAPPFirstByAppID 验证 NewOpenAPP 构造后 FirstByAppID 可正常查询。
// 历史缺陷：NewOpenAPP 漏赋 db 字段，查询方法调用即 nil panic。
func TestOpenAPPFirstByAppID(t *testing.T) {
	ctx := context.Background()
	appID := "pdao-test-app"

	db, _ := global.Database().Get(DBName())

	cleanup := func() {
		db.Unscoped().Where("app_id = ?", appID).Delete(&model.OpenAPP{})
	}
	cleanup()
	defer cleanup()

	require.NoError(t, db.Create(&model.OpenAPP{
		AppID:     appID,
		AppSecret: "test-secret",
		State:     attr.OpenAPPStateNormal,
	}).Error)

	record, err := NewOpenAPP().FirstByAppID(ctx, appID)
	assert.NoError(t, err)
	require.NotNil(t, record)
	assert.Equal(t, appID, record.AppID)
	assert.Equal(t, attr.OpenAPPStateNormal, record.State)
}
