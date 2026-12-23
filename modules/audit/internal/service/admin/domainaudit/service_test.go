package domainaudit_test

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/ecode"
	"server-api/modules/audit/internal/model"
	domainauditsvc "server-api/modules/audit/internal/service/admin/domainaudit"
	sharedecode "server-api/shared/ecode"
	"server-api/testhelper"
)

func TestMain(m *testing.M) { testhelper.RunMain(m, testhelper.SetupTestWithDB) }

// 本用例族的数据隔离：对象类型取本用例族标记（共享表的其他用例族不会撞），用后
// 即清（含失败运行残留）；操作者取 9201xx 段。
const svcTestObjectType = "t-svc-domain"

const svcTestActor1 uint = 920101

func setupDomainAuditSvcTest(t *testing.T) {
	t.Helper()
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&model.DomainAuditLog{}))
	cleanup := func() { db.Exec("DELETE FROM domain_audit_logs WHERE object_type = ?", svcTestObjectType) }
	cleanup()
	t.Cleanup(cleanup)
}

// seedDomainRows 固定序落 n 行（走 DAO 真实写路径，ID 递增序即写入序）；tweak
// 逐行改写（i 从 0 起），不传给缺省行（对象 obj-0..、动作 create）。
func seedDomainRows(t *testing.T, n int, tweak func(i int, row *model.DomainAuditLog)) []model.DomainAuditLog {
	t.Helper()
	rows := make([]model.DomainAuditLog, 0, n)
	for i := 0; i < n; i++ {
		row := model.DomainAuditLog{
			ObjectType: svcTestObjectType,
			ObjectID:   "obj-" + string(rune('a'+i)),
			ActionType: "create",
			ActorID:    svcTestActor1,
			Account:    "svc-export@t.com",
		}
		if tweak != nil {
			tweak(i, &row)
		}
		rows = append(rows, row)
	}
	d := dao.NewDomainAuditLog()
	for i := range rows {
		require.NoError(t, d.Create(context.Background(), &rows[i]))
	}
	return rows
}

// shrinkExportLimits 调小导出上限与分批（t.Cleanup 还原——count=2 复跑幂等；
// 两者皆包级变量便于测试验证超限拒绝与跨批游标）。
func shrinkExportLimits(t *testing.T, maxRows int64, batchSize int) {
	t.Helper()
	oldMax, oldBatch := domainauditsvc.ExportMaxRows, domainauditsvc.ExportBatchSize
	domainauditsvc.ExportMaxRows = maxRows
	domainauditsvc.ExportBatchSize = batchSize
	t.Cleanup(func() {
		domainauditsvc.ExportMaxRows = oldMax
		domainauditsvc.ExportBatchSize = oldBatch
	})
}

// TestList service 层：page 缺省（form 绑定零值 0）即首页、page_size 收敛、
// 全部筛选条件、start > end 与 page 越界报 10001。
func TestList(t *testing.T) {
	setupDomainAuditSvcTest(t)
	seedDomainRows(t, 3, func(i int, row *model.DomainAuditLog) {
		switch i {
		case 1:
			row.ObjectID = "obj-a" // obj-a 两行（create/update 两动作两操作者）
			row.ActionType = "update"
			row.ActorID = 920102
			row.Account = "svc-under_@t.com"
		case 2:
			row.ObjectID = "obj-c"
		}
	})
	svc := new(domainauditsvc.Service)

	// page 缺省=1（最新在前，id 倒序）；行字段映射
	res, err := svc.List(context.Background(), &domainauditsvc.ListRequest{ObjectType: svcTestObjectType})
	require.NoError(t, err)
	assert.Equal(t, int64(3), res.Total)
	require.Len(t, res.Items, 3)
	assert.Greater(t, res.Items[0].ID, res.Items[1].ID, "应 id 倒序（最新在前）")
	assert.Equal(t, "obj-c", res.Items[0].ObjectID)
	assert.Equal(t, uint(svcTestActor1), res.Items[0].ActorID)
	assert.Equal(t, svcTestObjectType, res.Items[0].ObjectType)

	// page_size 收敛语义：请求 2 收敛为 2；page_size 越界/非法取缺省 20（3 行全回）
	res, err = svc.List(context.Background(), &domainauditsvc.ListRequest{ObjectType: svcTestObjectType, Page: 2, PageSize: 2})
	require.NoError(t, err)
	require.Len(t, res.Items, 1, "page=2&page_size=2 应只剩第 3 行")
	assert.Equal(t, int64(3), res.Total)

	res, err = svc.List(context.Background(), &domainauditsvc.ListRequest{ObjectType: svcTestObjectType, PageSize: -5})
	require.NoError(t, err, "page_size 非法取缺省，不报错")
	require.Len(t, res.Items, 3)

	// 过滤条件：对象/动作/操作者精确 + 账号模糊（_ 字面转义）
	for _, c := range []struct {
		name string
		in   domainauditsvc.ListRequest
		want int64
	}{
		{name: "object_id", in: domainauditsvc.ListRequest{ObjectType: svcTestObjectType, ObjectID: "obj-a"}, want: 2},
		{name: "object_id+action_type", in: domainauditsvc.ListRequest{ObjectType: svcTestObjectType, ObjectID: "obj-a", ActionType: "update"}, want: 1},
		{name: "actor_id", in: domainauditsvc.ListRequest{ObjectType: svcTestObjectType, ActorID: 920102}, want: 1},
		{name: "account 模糊（_ 字面）", in: domainauditsvc.ListRequest{ObjectType: svcTestObjectType, Account: "under_"}, want: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, err := svc.List(context.Background(), &c.in)
			require.NoError(t, err)
			assert.Equal(t, c.want, res.Total)
		})
	}

	// start > end（date-only 与带时刻两形态）→ 10001
	for _, c := range []struct {
		name  string
		start string
		end   string
	}{
		{name: "date-only start=次日 end=当日", start: "2026-12-14", end: "2026-12-13"},
		{name: "带时刻 start>end", start: "2026-12-13 10:00:00", end: "2026-12-13 09:00:00"},
	} {
		t.Run(c.name, func(t *testing.T) {
			res, err := svc.List(context.Background(),
				&domainauditsvc.ListRequest{ObjectType: svcTestObjectType, Start: c.start, End: c.end})
			require.Error(t, err)
			assert.True(t, xerror.IsXCode(err, sharedecode.ErrorBadRequest), "start 晚于 end 应报 10001，got %v", err)
			assert.Nil(t, res)
		})
	}

	// 非法时间参数 → 10001
	_, err = svc.List(context.Background(), &domainauditsvc.ListRequest{ObjectType: svcTestObjectType, Start: "not-a-time"})
	assert.True(t, xerror.IsXCode(err, sharedecode.ErrorBadRequest))

	// page 越界 → 10001（page<0；page==0 缺省合法已由上面首查覆盖；>10000 深翻页防护）
	for _, page := range []int{-1, 10001, 2147483648} {
		_, err = svc.List(context.Background(), &domainauditsvc.ListRequest{ObjectType: svcTestObjectType, Page: page})
		assert.True(t, xerror.IsXCode(err, sharedecode.ErrorBadRequest), "page=%d 越界应报 10001，got %v", page, err)
	}
}

// TestFacets 筛选项词表：去重升序（同表共享其他用例族数据——只断本族标记的
// 成员与全局有序性，不做全量等值断言）。
func TestFacets(t *testing.T) {
	setupDomainAuditSvcTest(t)
	seedDomainRows(t, 4, func(i int, row *model.DomainAuditLog) {
		row.ActionType = []string{"create", "update", "create", "delete"}[i]
	})
	res, err := new(domainauditsvc.Service).Facets(context.Background())
	require.NoError(t, err)

	require.NotNil(t, res.ObjectTypes, "objectTypes 空表也应是空切片非 nil")
	require.NotNil(t, res.ActionTypes, "actionTypes 空表也应是空切片非 nil")

	assert.Contains(t, res.ObjectTypes, svcTestObjectType)
	assert.Equal(t, 1, countOf(res.ObjectTypes, svcTestObjectType), "词表应去重")

	assert.Contains(t, res.ActionTypes, "create")
	assert.Contains(t, res.ActionTypes, "update")
	assert.Contains(t, res.ActionTypes, "delete")
	assert.Equal(t, 1, countOf(res.ActionTypes, "create"), "动作词表应去重（create 两行合一）")

	assert.True(t, sortedStrings(res.ObjectTypes), "objectTypes 应升序")
	assert.True(t, sortedStrings(res.ActionTypes), "actionTypes 应升序")
}

func countOf(vals []string, v string) int {
	n := 0
	for _, s := range vals {
		if s == v {
			n++
		}
	}
	return n
}

func sortedStrings(vals []string) bool {
	for i := 1; i < len(vals); i++ {
		if vals[i-1] > vals[i] {
			return false
		}
	}
	return true
}

// TestExportCSV CSV 流式导出：UTF-8 BOM、表头列名与列序对齐约束枚举、
// RFC 4180 转义不改写内容（含逗号与双引号的 JSON 快照原文原样往返）、
// 跨多批游标不重不漏。
func TestExportCSV(t *testing.T) {
	setupDomainAuditSvcTest(t)
	shrinkExportLimits(t, 10000, 2)

	const snapshot = `{"note":"含,逗号与\"引号","v":3}`
	// 注入样本行（第 6 行）：account 与 object_type 以公式起始字符开头，经
	// account 模糊过滤单独导出对拍（该行 object_type 不匹配主导出的过滤条件、
	// 不进主表——既有断言的行数与序不受影响）
	rows := seedDomainRows(t, 6, func(i int, row *model.DomainAuditLog) {
		switch i {
		case 2:
			row.After = snapshot
		case 5:
			row.Account = `=cmd|' /c calc'!A0`
			row.ObjectType = "@x"
		}
	})
	// 注入样本行的 object_type 不在用例族清理圈内（setup 只清 svcTestObjectType
	// 标记行）——补口删除，保 count=2 复跑幂等（残留行会被 account 模糊过滤
	// 二次命中）
	db, err := global.Database().Get(dao.DBName())
	require.NoError(t, err)
	t.Cleanup(func() { db.Exec("DELETE FROM domain_audit_logs WHERE object_type = '@x'") })

	var gotContentType, gotFilename string
	var buf bytes.Buffer
	err = new(domainauditsvc.Service).Export(context.Background(),
		&domainauditsvc.ExportRequest{ObjectType: svcTestObjectType, Format: "csv"},
		&buf, func(contentType, filename string) {
			gotContentType, gotFilename = contentType, filename
		})
	require.NoError(t, err)

	// onHeaders：内容类型与文件名（时间戳段 YYYYMMDD-HHMMSS 逐段精确断言）
	assert.Equal(t, "text/csv; charset=utf-8", gotContentType)
	assert.Regexp(t, `^domain-audits-\d{8}-\d{6}\.csv$`, gotFilename,
		"文件名时间戳应为 YYYYMMDD-HHMMSS 形态")

	// UTF-8 BOM
	require.True(t, bytes.HasPrefix(buf.Bytes(), []byte{0xEF, 0xBB, 0xBF}), "CSV 应以 UTF-8 BOM 开头")

	rec := csv.NewReader(bytes.NewReader(buf.Bytes()[3:])) // 跳过 BOM
	table, err := rec.ReadAll()
	require.NoError(t, err)
	require.NotEmpty(t, table)
	// 表头与约束枚举逐项相等（中文列名、列序：时间第 2 位、动作第 9 位）
	assert.Equal(t, []string{
		"ID", "时间", "操作人ID", "操作账号", "来源IP", "请求ID",
		"对象类型", "对象ID", "动作", "变更前", "变更后",
	}, table[0], "表头列名与列序应与约束枚举逐字一致")
	require.Len(t, table, 6, "表头外应恰 5 条数据行（5 行跨 ExportBatchSize=2 的 3 批不重不漏）")

	ids := make(map[string]bool, len(table)-1)
	found := false
	for _, r := range table[1:] {
		require.Len(t, r, 11, "数据行应同 11 列")
		ids[r[0]] = true
		// 时间列（第 2 位）：本地时区 RFC3339（带偏移的秒级时刻），可解析且为行的
		// 创建时刻附近（行刚落库——用宽松窗口对齐，避免 DB 取时与断言取时的钟差）
		created, err := time.Parse(time.RFC3339, r[1])
		require.NoError(t, err, "时间列应为 RFC3339：%q", r[1])
		assert.WithinDuration(t, created, time.Now(), 5*time.Minute, "时间列应为行的创建时刻")
		if r[10] == snapshot { // 变更后列（第 11 位）
			found = true
		}
	}
	assert.Len(t, ids, 5, "5 个唯一 id（跨批游标不重复）")
	assert.True(t, found, "含逗号与双引号的 JSON 快照应原样往返（RFC 4180 转义不改写内容）")

	// 行序与 DAO 写入序对拍：id 倒序导出（最新在前）
	assert.Equal(t, strconv.FormatUint(uint64(rows[4].ID), 10), table[1][0], "首条数据行应为最新一行")

	// CSV 公式注入防护（OWASP CSV Injection）：以公式起始字符（=/+/-/@/Tab/CR）
	// 开头的自由文本列加 ' 前缀（Excel 视其为文本标记，不再当公式执行）；
	// 普通值列不受影响（前缀只加在危险首字符上）
	for _, r := range table[1:] {
		assert.Equal(t, "svc-export@t.com", r[3], "普通账号列不应加前缀")
		assert.Equal(t, svcTestObjectType, r[6], "普通对象类型列不应加前缀")
	}

	var bufInject bytes.Buffer
	require.NoError(t, new(domainauditsvc.Service).Export(context.Background(),
		&domainauditsvc.ExportRequest{Account: "calc", Format: "csv"},
		&bufInject, func(_, _ string) {}))
	recInject := csv.NewReader(bytes.NewReader(bufInject.Bytes()[3:])) // 跳过 BOM
	tableInject, err := recInject.ReadAll()
	require.NoError(t, err)
	require.Len(t, tableInject, 2, "account 模糊过滤应恰命中注入样本一行")
	assert.Equal(t, "'=cmd|' /c calc'!A0", tableInject[1][3], "公式起始字符开头的账号列应加 ' 前缀")
	assert.Equal(t, "'@x", tableInject[1][6], "公式起始字符开头的对象类型列应加 ' 前缀")
}

// TestExportJSON JSON 流式导出：合法 JSON 数组；before/after 合法 JSON 原样
// 内嵌、空串输出 null、非法 JSON 历史字符串安全回退为字符串不炸。
func TestExportJSON(t *testing.T) {
	setupDomainAuditSvcTest(t)
	seedDomainRows(t, 3, func(i int, row *model.DomainAuditLog) {
		switch i {
		case 0:
			row.Before = `{"k":1}`
		case 1:
			row.Before = "" // 缺省即空串
		case 2:
			row.Before = `not-json{`
		}
	})

	var gotContentType string
	var buf bytes.Buffer
	err := new(domainauditsvc.Service).Export(context.Background(),
		&domainauditsvc.ExportRequest{ObjectType: svcTestObjectType, Format: "json"},
		&buf, func(contentType, _ string) { gotContentType = contentType })
	require.NoError(t, err)
	assert.Equal(t, "application/json; charset=utf-8", gotContentType)

	// 整体为合法 JSON 数组
	var arr []json.RawMessage
	require.NoError(t, json.Unmarshal(buf.Bytes(), &arr), "输出应为合法 JSON 数组")
	require.Len(t, arr, 3)

	assert.Contains(t, buf.String(), `"before":{"k":1}`, "合法 JSON 快照应原样内嵌（非字符串再转义）")
	assert.Contains(t, buf.String(), `"before":null`, "空串快照应输出 null")
	assert.Contains(t, buf.String(), `"before":"not-json{"`, "非法 JSON 历史字符串应安全回退为字符串")
}

// TestExportTooMany 超限拒绝：上限调小到 3、落 4 行 → 12002（400），响应头
// 回调不触发、零字节写出（拒绝发生在确定游标快照之前）。
func TestExportTooMany(t *testing.T) {
	setupDomainAuditSvcTest(t)
	shrinkExportLimits(t, 3, 2)
	seedDomainRows(t, 4, nil)

	headersCalled := false
	var buf bytes.Buffer
	err := new(domainauditsvc.Service).Export(context.Background(),
		&domainauditsvc.ExportRequest{ObjectType: svcTestObjectType},
		&buf, func(_, _ string) { headersCalled = true })
	require.Error(t, err)
	assert.True(t, xerror.IsXCode(err, ecode.AuditExportTooMany), "超限应报 12002，got %v", err)
	assert.True(t, xerror.IsErrorCode(err, 12002))
	assert.False(t, headersCalled, "超限拒绝不应写出响应头")
	assert.Empty(t, buf.Bytes(), "超限拒绝不应写出任何字节")

	// 对照：不超限的同筛选导出可走通
	shrinkExportLimits(t, 4, 2)
	buf.Reset()
	err = new(domainauditsvc.Service).Export(context.Background(),
		&domainauditsvc.ExportRequest{ObjectType: svcTestObjectType},
		&buf, func(_, _ string) {})
	require.NoError(t, err)
}

// TestExportFormatAndRange 非法 format 与时间区间校验：format 只认 csv|json
// （缺省 csv）；start > end 与非法时间 → 10001；校验先于 Count（零字节零头）。
func TestExportFormatAndRange(t *testing.T) {
	setupDomainAuditSvcTest(t)
	seedDomainRows(t, 1, nil)
	svc := new(domainauditsvc.Service)

	for _, format := range []string{"", "csv", "json"} {
		var buf bytes.Buffer
		err := svc.Export(context.Background(),
			&domainauditsvc.ExportRequest{ObjectType: svcTestObjectType, Format: format},
			&buf, func(_, _ string) {})
		require.NoError(t, err, "format=%q 应合法（空串缺省 csv）", format)
	}

	// 错误分支：校验先于任何写出——零字节、onHeaders 未回调
	for _, c := range []struct {
		name string
		in   domainauditsvc.ExportRequest
	}{
		{name: "非法 format=xml", in: domainauditsvc.ExportRequest{ObjectType: svcTestObjectType, Format: "xml"}},
		{name: "start 晚于 end", in: domainauditsvc.ExportRequest{ObjectType: svcTestObjectType, Start: "2026-12-14", End: "2026-12-13"}},
		{name: "非法时间", in: domainauditsvc.ExportRequest{ObjectType: svcTestObjectType, End: "31-02-2026 25:00"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			var buf bytes.Buffer
			headersCalled := false
			err := svc.Export(context.Background(), &c.in, &buf, func(_, _ string) { headersCalled = true })
			assert.True(t, xerror.IsXCode(err, sharedecode.ErrorBadRequest), "应报 10001，got %v", err)
			assert.Empty(t, buf.Bytes(), "校验失败应零字节写出")
			assert.False(t, headersCalled, "校验失败不应回调响应头")
		})
	}
}
