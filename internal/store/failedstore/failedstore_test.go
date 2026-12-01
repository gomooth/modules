package failedstore_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/store/failedstore"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestSaveJobFailureRoundtrip 验证失败任务记录写入（表行为级验证，模型不导出）。
func TestSaveJobFailureRoundtrip(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(failedstore.MigrateModels()...))

	ctx := context.Background()
	in := failedstore.JobFailure{
		Name:    "test-job",
		Args:    `["k:v"]`,
		Payload: `{"code":1}`,
		Errors:  "boom",
	}
	require.NoError(t, failedstore.SaveJobFailure(ctx, db, in))

	var name, errs string
	var handled bool
	row := db.Table("failed_jobs").Where("job_name = ?", "test-job").
		Select("job_name", "errors", "handled").Row()
	require.NoError(t, row.Scan(&name, &errs, &handled))
	assert.Equal(t, "test-job", name)
	assert.Equal(t, "boom", errs)
	assert.False(t, handled, "新失败记录应为未处理态")
}

// TestSaveListenerFailureRoundtrip 验证失败消费记录写入。
func TestSaveListenerFailureRoundtrip(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(failedstore.MigrateModels()...))

	ctx := context.Background()
	in := failedstore.ListenerFailure{
		Group:   "test-group",
		Topic:   "test-topic",
		Msg:     "hello",
		Payload: `{"code":1}`,
		Reason:  "handler panic",
	}
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, in))

	var group, topic, reason string
	row := db.Table("failed_listeners").Where("consume_group = ? AND topic = ?", "test-group", "test-topic").
		Select("consume_group", "topic", "failed_reason").Row()
	require.NoError(t, row.Scan(&group, &topic, &reason))
	assert.Equal(t, "test-group", group)
	assert.Equal(t, "test-topic", topic)
	assert.Equal(t, "handler panic", reason)
}

// TestListAndMarkListenerFailures 失败闭环的读/标记路径（production-ready
// item 4）：状态位列 + 未处理查询 + 标记后不再出现 + 分页。
func TestListAndMarkListenerFailures(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(failedstore.MigrateModels()...))
	t.Cleanup(func() {
		db.Exec("DELETE FROM failed_listeners WHERE topic LIKE 'fl-test%'")
		db.Exec("DELETE FROM failed_jobs WHERE job_name LIKE 'fl-test%'")
	})

	// 隔离：清掉本测试历史残留（此前失败运行可能留行）
	db.Exec("DELETE FROM failed_listeners WHERE topic LIKE 'fl-test%'")
	db.Exec("DELETE FROM failed_jobs WHERE job_name LIKE 'fl-test%'")

	// 差值断言（共享 MySQL 库含其他测试留下的未处理行，全表 count 不可作绝对值）
	_, totalBefore, err := failedstore.ListFailures(context.Background(), db, "listeners", 0, 1)
	require.NoError(t, err)
	_, jobTotalBefore, err := failedstore.ListFailures(context.Background(), db, "jobs", 0, 1)
	require.NoError(t, err)

	ctx := context.Background()
	for i := 1; i <= 3; i++ {
		require.NoError(t, failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
			Group:  "fl-test-group",
			Topic:  fmt.Sprintf("fl-test-topic-%d", i),
			Msg:    fmt.Sprintf("msg-%d", i),
			Reason: "boom",
		}))
	}
	require.NoError(t, failedstore.SaveJobFailure(ctx, db, failedstore.JobFailure{
		Name: "fl-test-job", Errors: "boom",
	}))

	// 只列 listener 未处理行（DESC 序：新插入的 3 行 id 最大，居首）
	recs, total, err := failedstore.ListFailures(ctx, db, "listeners", 0, 2)
	require.NoError(t, err)
	assert.Equal(t, totalBefore+3, total, "未处理 listener 总数增 3")
	require.Len(t, recs, 2, "分页 limit=2")
	assert.Equal(t, "fl-test-topic-3", recs[0].Topic, "DESC 序首行为最新")
	assert.False(t, recs[0].Handled)

	// jobs 目标互不串
	_, jobTotal, err := failedstore.ListFailures(ctx, db, "jobs", 0, 10)
	require.NoError(t, err)
	assert.Equal(t, jobTotalBefore+1, jobTotal)

	// 标记 handled（compensated=false）
	require.NoError(t, failedstore.MarkListenerHandled(ctx, db, recs[0].ID, false))

	_, total2, err := failedstore.ListFailures(ctx, db, "listeners", 0, 10)
	require.NoError(t, err)
	assert.Equal(t, totalBefore+2, total2, "标记后未处理数减一")

	// 状态位持久化（compensated 单独标记；offset 1 首行 = DESC 第 2 行，仍是 fl-test 行）
	recs2, _, err := failedstore.ListFailures(ctx, db, "listeners", 1, 10)
	require.NoError(t, err)
	require.NotEmpty(t, recs2)
	require.NoError(t, failedstore.MarkListenerHandled(ctx, db, recs2[0].ID, true))
	var handled, compensated bool
	require.NoError(t, db.Table("failed_listeners").Where("id = ?", recs2[0].ID).
		Select("handled", "compensated").Row().Scan(&handled, &compensated))
	assert.True(t, handled)
	assert.True(t, compensated)
}

// TestListFailuresBadTarget 非法 target 报错。
func TestListFailuresBadTarget(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	_, _, err = failedstore.ListFailures(context.Background(), db, "nope", 0, 10)
	assert.Error(t, err)
}

// TestGetListenerFailure replay 按 id 取原始消息（失败闭环）。
func TestGetListenerFailure(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(failedstore.MigrateModels()...))
	t.Cleanup(func() { db.Exec("DELETE FROM failed_listeners WHERE topic = 'fl-get-test'") })

	ctx := context.Background()
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
		Group: "fl-get-group", Topic: "fl-get-test", Msg: "original-msg", Reason: "boom",
	}))

	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 50)
	require.NoError(t, err)
	var id uint64
	found := false
	for _, r := range recs {
		if r.Topic == "fl-get-test" {
			id, found = r.ID, true
		}
	}
	require.True(t, found, "fl-get-test 行应在未处理列表")

	got, err := failedstore.GetListenerFailure(ctx, db, id)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Equal(t, "fl-get-test", got.Topic)
	assert.Equal(t, "original-msg", got.Msg)
	assert.Equal(t, "fl-get-group", got.Group)

	none, err := failedstore.GetListenerFailure(ctx, db, 99999999)
	require.NoError(t, err)
	assert.Nil(t, none, "不存在的 id 返回 nil")
}
