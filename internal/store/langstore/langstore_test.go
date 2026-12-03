package langstore_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/internal/store/langstore"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// TestLoadAllRoundtrip 验证语言包条目写入与分页读取（模型不导出，行为级验证）。
func TestLoadAllRoundtrip(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, langstore.MigrateTables()))

	ctx := context.Background()

	// 清理历史数据保证隔离
	cleanup := func() {
		db.Exec("DELETE FROM langs WHERE code >= 990000")
	}
	cleanup()
	t.Cleanup(cleanup)

	seed := []langstore.Entry{
		{Code: 990001, Lang: "zh-CN", Content: "测试文案一"},
		{Code: 990002, Lang: "zh-CN", Content: "测试文案二"},
		{Code: 990001, Lang: "en-US", Content: "test message"},
	}
	for _, e := range seed {
		require.NoError(t, langstore.SaveEntry(ctx, db, e))
	}

	got, err := langstore.LoadAll(ctx, db)
	require.NoError(t, err)

	gotMap := map[int]map[string]string{}
	for _, e := range got {
		if e.Code < 990000 {
			continue // 排除库中既有数据
		}
		if gotMap[e.Code] == nil {
			gotMap[e.Code] = map[string]string{}
		}
		gotMap[e.Code][e.Lang] = e.Content
	}
	assert.Equal(t, "测试文案一", gotMap[990001]["zh-CN"])
	assert.Equal(t, "test message", gotMap[990001]["en-US"])
	assert.Equal(t, "测试文案二", gotMap[990002]["zh-CN"])
}

// TestDistinctLangs 单列去重查询：多行同语言合并为单值；软删行与
// LoadAll 同口径排除（发现集合不得把已删语言点进清空点名）。
func TestDistinctLangs(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, langstore.MigrateTables()))

	ctx := context.Background()
	cleanup := func() { db.Exec("DELETE FROM langs WHERE code >= 992000") }
	cleanup()
	t.Cleanup(cleanup)

	seed := []langstore.Entry{
		{Code: 992001, Lang: "zh-CN", Content: "x"},
		{Code: 992002, Lang: "zh-CN", Content: "x"},
		{Code: 992003, Lang: "en-US", Content: "x"},
		{Code: 992004, Lang: "zz-ZZ", Content: "x"}, // 软删对象
	}
	for _, e := range seed {
		require.NoError(t, langstore.SaveEntry(ctx, db, e))
	}
	require.NoError(t, db.Exec(
		"UPDATE langs SET deleted_at = CURRENT_TIMESTAMP WHERE code = 992004 AND lang = 'zz-ZZ'").Error)

	langs, err := langstore.DistinctLangs(ctx, db)
	require.NoError(t, err)

	assert.Contains(t, langs, "zh-CN", "多行同语言去重后应在集合")
	assert.Contains(t, langs, "en-US", "正常语言应在集合")
	assert.NotContains(t, langs, "zz-ZZ", "软删行应排除（与 LoadAll 同口径）")

	cnt := 0
	for _, l := range langs {
		if l == "zh-CN" {
			cnt++
		}
	}
	assert.Equal(t, 1, cnt, "多行同语言应合并为单值")
}

// TestLoadAllPaginated 验证分页边界：超过单页条目全部读出。
func TestLoadAllPaginated(t *testing.T) {
	db, err := global.Database().Get("platform")
	require.NoError(t, err)
	require.NoError(t, testhelper.MigrateTablesForTest(db, langstore.MigrateTables()))

	ctx := context.Background()
	cleanup := func() { db.Exec("DELETE FROM langs WHERE code >= 991000") }
	cleanup()
	t.Cleanup(cleanup)

	// 写入 250 条（分页 100，覆盖 2 页满 + 1 页不满的边界）
	for i := range 250 {
		require.NoError(t, langstore.SaveEntry(ctx, db, langstore.Entry{
			Code:    991000 + i,
			Lang:    "zh-CN",
			Content: "x",
		}))
	}

	got, err := langstore.LoadAll(ctx, db)
	require.NoError(t, err)

	cnt := 0
	for _, e := range got {
		if e.Code >= 991000 {
			cnt++
		}
	}
	assert.Equal(t, 250, cnt, "分页读取应取全量（含不满页）")
}
