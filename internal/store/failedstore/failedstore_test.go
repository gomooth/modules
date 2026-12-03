package failedstore_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gomooth/xerror"
	"github.com/gomooth/xerror/xcode"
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
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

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
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

	ctx := context.Background()
	in := failedstore.ListenerFailure{
		Engine:  "test-engine",
		Group:   "test-group",
		Topic:   "test-topic",
		Msg:     "hello",
		Payload: `{"code":1}`,
		Reason:  "handler panic",
	}
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, in))

	var engine, group, topic, reason string
	row := db.Table("failed_listeners").Where("consume_group = ? AND topic = ?", "test-group", "test-topic").
		Select("engine", "consume_group", "topic", "failed_reason").Row()
	require.NoError(t, row.Scan(&engine, &group, &topic, &reason))
	assert.Equal(t, "test-engine", engine, "来源引擎应落列")
	assert.Equal(t, "test-group", group)
	assert.Equal(t, "test-topic", topic)
	assert.Equal(t, "handler panic", reason)
}

// TestListAndMarkListenerFailures 失败闭环的读/标记路径：
// 状态位列 + 未处理查询 + 标记后不再出现 + 分页。
func TestListAndMarkListenerFailures(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))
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
			Engine: "fl-test-engine",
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
	assert.Equal(t, "fl-test-engine", recs[0].Engine, "来源引擎应按列名映射回填")
	assert.Equal(t, "fl-test-group", recs[0].Group, "消费组应按列名映射回填")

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
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))
	t.Cleanup(func() { db.Exec("DELETE FROM failed_listeners WHERE topic = 'fl-get-test'") })

	ctx := context.Background()
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
		Engine: "fl-get-engine", Group: "fl-get-group", Topic: "fl-get-test", Msg: "original-msg", Reason: "boom",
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
	assert.Equal(t, "fl-get-engine", got.Engine, "按 id 取记录应回填来源引擎")
	assert.Equal(t, "fl-get-test", got.Topic)
	assert.Equal(t, "original-msg", got.Msg)
	assert.Equal(t, "fl-get-group", got.Group)

	none, err := failedstore.GetListenerFailure(ctx, db, 99999999)
	require.NoError(t, err)
	assert.Nil(t, none, "不存在的 id 返回 nil")
}

// TestFailureReason 失败原因格式化：可读原因在前（超时/取消带中文前缀）、
// 调用栈在后；nil 返回空串。
func TestFailureReason(t *testing.T) {
	assert.Equal(t, "", failedstore.FailureReason(nil))
	assert.Equal(t, "boom", failedstore.FailureReason(errors.New("boom")))
	assert.True(t, strings.HasPrefix(failedstore.FailureReason(context.DeadlineExceeded), "超时："))
	assert.True(t, strings.HasPrefix(failedstore.FailureReason(context.Canceled), "取消："))

	panicErr := xerror.Errorf("panic: %v (job %q)", "boom", "unit.job")
	reason := failedstore.FailureReason(panicErr)
	assert.True(t, strings.HasPrefix(reason, "panic: boom (job \"unit.job\")\n"),
		"应以可读错误消息加换行开头，实际：%q", reason)
	assert.Contains(t, reason, "failedstore_test.TestFailureReason")

	// 带业务码的 XError：取不含错误码前缀的可读文案 + 调用栈
	coded := xerror.NewXCode(xcode.NewWithMessage(19999, "业务处理失败"))
	codedReason := failedstore.FailureReason(coded)
	assert.True(t, strings.HasPrefix(codedReason, "业务处理失败\n"),
		"带业务码的 XError 应去掉错误码前缀，实际：%q", codedReason)
	assert.NotContains(t, codedReason, "19999")
	assert.Contains(t, codedReason, "failedstore_test.TestFailureReason")

	// 包装超时的 XError：超时前缀与调用栈并存
	wrapped := xerror.Wrap(context.DeadlineExceeded, "op")
	wrappedReason := failedstore.FailureReason(wrapped)
	assert.True(t, strings.HasPrefix(wrappedReason, "超时："),
		"包装超时的 XError 应带「超时：」前缀，实际：%q", wrappedReason)
	assert.Contains(t, wrappedReason, "op")
	assert.Contains(t, wrappedReason, "failedstore_test.TestFailureReason")
}

// TestSaveFailureKeepsLongContent 两张失败表的内容列（args/payload/errors、
// msg/failed_payload/failed_reason）须完整保存超过 256 字节的长内容，不得截断。
func TestSaveFailureKeepsLongContent(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

	const (
		jobName = "fl-long-content-job"
		topic   = "fl-long-content-topic"
	)
	clean := func() {
		_ = db.Exec("DELETE FROM failed_jobs WHERE job_name = ?", jobName).Error
		_ = db.Exec("DELETE FROM failed_listeners WHERE topic = ?", topic).Error
	}
	clean()
	t.Cleanup(clean)

	makeLong := func(prefix, suffix string, total int) string {
		bodyLen := total - len(prefix) - len(suffix)
		require.Positive(t, bodyLen)
		return prefix + strings.Repeat("x", bodyLen) + suffix
	}

	longArgs := makeLong(`["arg-head:`, `:arg-tail"]`, 2000)
	longPayload := makeLong(`{"payload":"`, `","end":true}`, 2000)
	longErrors := makeLong("panic: boom (job \"fl-long-content-job\")\nserver-api/frame.go:1\n", "\nserver-api/tail_frame.go:999", 2000)
	longMsg := makeLong(`{"msg":"`, `","tail":"end"}`, 2000)
	longListenerPayload := makeLong(`{"err_payload":"`, `","done":true}`, 2000)
	longReason := makeLong("handler failed\nserver-api/consumer.go:10\n", "\nserver-api/consumer_tail.go:888", 2000)

	ctx := context.Background()
	require.NoError(t, failedstore.SaveJobFailure(ctx, db, failedstore.JobFailure{
		Name:    jobName,
		Args:    longArgs,
		Payload: longPayload,
		Errors:  longErrors,
	}))
	require.NoError(t, failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
		Group:   "fl-long-group",
		Topic:   topic,
		Msg:     longMsg,
		Payload: longListenerPayload,
		Reason:  longReason,
	}))

	var gotArgs, gotPayload, gotErrors string
	require.NoError(t, db.Table("failed_jobs").
		Where("job_name = ?", jobName).
		Order("id DESC").Limit(1).
		Select("job_args", "payload", "errors").
		Row().Scan(&gotArgs, &gotPayload, &gotErrors))
	assert.Equal(t, longArgs, gotArgs, "failed_jobs.job_args 应完整保存 2000 字节内容")
	assert.Equal(t, longPayload, gotPayload, "failed_jobs.payload 应完整保存 2000 字节内容")
	assert.Equal(t, longErrors, gotErrors, "failed_jobs.errors 应完整保存 2000 字节内容")

	var gotMsg, gotListenerPayload, gotReason string
	require.NoError(t, db.Table("failed_listeners").
		Where("topic = ?", topic).
		Order("id DESC").Limit(1).
		Select("msg", "failed_payload", "failed_reason").
		Row().Scan(&gotMsg, &gotListenerPayload, &gotReason))
	assert.Equal(t, longMsg, gotMsg, "failed_listeners.msg 应完整保存 2000 字节内容")
	assert.Equal(t, longListenerPayload, gotListenerPayload, "failed_listeners.failed_payload 应完整保存 2000 字节内容")
	assert.Equal(t, longReason, gotReason, "failed_listeners.failed_reason 应完整保存 2000 字节内容")
}

// TestSaveListenerFailureNilDBNotSuccess 空 db 句柄写入应返回 ErrDBNil，不得静默成功。
func TestSaveListenerFailureNilDBNotSuccess(t *testing.T) {
	ctx := context.Background()
	in := failedstore.ListenerFailure{Topic: "t"}

	assert.ErrorIs(t, failedstore.SaveListenerFailure(ctx, nil, in), failedstore.ErrDBNil)
	assert.ErrorIs(t, failedstore.SaveListenerFailureCompensated(ctx, nil, in), failedstore.ErrDBNil)
}

// TestSaveListenerFailureCompensatedHiddenFromList 已补偿留痕写入后置 handled/compensated/handled_at，
// 且不出现在未处理失败列表中。
func TestSaveListenerFailureCompensatedHiddenFromList(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, failedstore.MigrateTables()))

	const topic = "test-compensated-topic"
	clean := func() {
		_ = db.Exec("DELETE FROM failed_listeners WHERE topic = ?", topic).Error
	}
	clean()
	t.Cleanup(clean)

	ctx := context.Background()
	require.NoError(t, failedstore.SaveListenerFailureCompensated(ctx, db, failedstore.ListenerFailure{
		Group:  "g",
		Topic:  topic,
		Msg:    "m",
		Reason: "r",
	}))

	var handled, compensated bool
	var handledAt *int64
	require.NoError(t, db.Table("failed_listeners").
		Where("topic = ?", topic).
		Order("id DESC").Limit(1).
		Select("handled", "compensated", "handled_at").
		Row().Scan(&handled, &compensated, &handledAt))
	assert.True(t, handled)
	assert.True(t, compensated)
	assert.NotNil(t, handledAt)

	recs, _, err := failedstore.ListFailures(ctx, db, "listeners", 0, 500)
	require.NoError(t, err)
	for _, r := range recs {
		assert.NotEqual(t, topic, r.Topic, "已补偿留痕不应出现在未处理列表")
	}
}
