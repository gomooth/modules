package domainaudit

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/gomooth/xerror"

	"server-api/modules/audit/internal/dao"
	auditcode "server-api/modules/audit/internal/ecode"
	"server-api/modules/audit/internal/filter"
	"server-api/modules/audit/internal/model"
	"server-api/shared/ecode"
)

// 导出上限与分批：单次导出最多 ExportMaxRows 行（先 Count 超限拒绝——流式
// 写出免深分页但不免滥用，上限防全量拖库）；游标每批 ExportBatchSize 行。
// 包级变量便于测试调小验证超限拒绝与跨批游标。
var (
	ExportMaxRows int64 = 10000
	// ExportBatchSize 与 pager.MaxPageSize 同值：游标批量取已顶着平台单页上限，
	// 调大无余量（上限在 pager），调小走测试注入。
	ExportBatchSize = 500
)

// 导出格式（ExportRequest.Format；缺省 csv）。
const (
	exportFormatCSV  = "csv"
	exportFormatJSON = "json"
)

// csvHeader 表头 11 列（与数据行字段序一一对应；列名与列序按约束枚举逐字：
// ID,时间,操作人ID,操作账号,来源IP,请求ID,对象类型,对象ID,动作,变更前,变更后
// ——时间在第 2 位、动作在第 9 位）。
var csvHeader = []string{
	"ID", "时间", "操作人ID", "操作账号", "来源IP", "请求ID",
	"对象类型", "对象ID", "动作", "变更前", "变更后",
}

// Export 流式导出领域审计日志（id 倒序）：先校验 format 与时间区间，再 Count
// 超限拒绝（12002，400），随后取首个游标快照并回调 onHeaders 写响应头
// （Content-Type 与带时间戳的文件名），最后游标分批写出 CSV（BOM + 表头）
// 或流式 JSON 数组。
//
// 错误契约：校验与超限拒绝都发生在任何字节写出之前——返回 error 且调用方尚未
// 写出（onHeaders 未回调）时可安全回退为标准 JSON 错误体；写出开始后的批次/
// 编码失败同样返回 error 并记 Warn（响应头已发出，流无法回退，调用方不得再
// 写错误体——控制器以 Writer.Written() 区分）。
func (s *Service) Export(ctx context.Context, in *ExportRequest, w io.Writer, onHeaders func(contentType, filename string)) error {
	format := in.Format
	if format == "" {
		format = exportFormatCSV
	}
	if format != exportFormatCSV && format != exportFormatJSON {
		return xerror.NewXCode(ecode.ErrorBadRequest)
	}
	f, err := buildFilter(conditionsOfExport(in))
	if err != nil {
		return err
	}

	// Count 与首批之间非强一致：并发写窗口内可能略超限导出——防滥用语义下的
	// 可接受误差（上限拦截不求精确截断，不加锁）
	total, err := dao.NewDomainAuditLog().Count(ctx, f)
	if err != nil {
		return xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}
	if total > ExportMaxRows {
		return xerror.NewXCode(auditcode.AuditExportTooMany)
	}

	// 首批批次防御：包级变量被置 0/负时退化为逐行批，免死循环与越界
	batch := ExportBatchSize
	if batch <= 0 {
		batch = 1
	}
	// 首个游标快照：首批评定后响应头才落（文件名带时间戳，导出范围自此锚定）
	rows, err := dao.NewDomainAuditLog().ListBatch(ctx, f, 0, batch)
	if err != nil {
		return xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
	}

	filename := "domain-audits-" + time.Now().Format("20060102-150405")
	switch format {
	case exportFormatCSV:
		onHeaders("text/csv; charset=utf-8", filename+".csv")
		err = writeCSV(ctx, w, f, batch, rows)
	default:
		onHeaders("application/json; charset=utf-8", filename+".json")
		err = writeJSON(ctx, w, f, batch, rows)
	}
	if err != nil {
		// 中途失败：响应头已发出、写一半的流回不去，记 Warn 留运维痕迹
		slog.WarnContext(ctx, "domain audit export aborted mid-stream", "error", err.Error())
	}
	return err
}

// batchRows 首批 rows 起游标分批消费（id 倒序：每批末行 id 为下批开边界锚点
// ——游标只降不升，导出期间新落库的更高 id 行不会混入，不重不漏）；
// len(rows) 不足批大小说明已取尽，不再多发空查询。write 返回错误即中止。
func batchRows(ctx context.Context, f filter.DomainAuditLog, batch int, first []*model.DomainAuditLog, write func(*model.DomainAuditLog) error) error {
	d := dao.NewDomainAuditLog()
	rows, cursor := first, uint(0)
	// 循环内查询为游标分批既定形态、非 N+1（至多 ExportMaxRows/ExportBatchSize 次）
	for {
		for _, row := range rows {
			if err := write(row); err != nil {
				return xerror.Wrap(err, "domain audit export: write row failed")
			}
		}
		if len(rows) < batch {
			return nil
		}
		cursor = rows[len(rows)-1].ID
		next, err := d.ListBatch(ctx, f, cursor, batch)
		if err != nil {
			return xerror.WrapWithXCode(err, ecode.ErrorHandleFailed)
		}
		rows = next
	}
}

// writeCSV 写出 CSV：UTF-8 BOM + 表头 + 数据行。RFC 4180 转义由 encoding/csv
// 承担（含引号/逗号/换行的字段加引号改写的是编码不是内容——原文可原样往返）。
func writeCSV(ctx context.Context, w io.Writer, f filter.DomainAuditLog, batch int, rows []*model.DomainAuditLog) error {
	if _, err := w.Write([]byte{0xEF, 0xBB, 0xBF}); err != nil {
		return xerror.Wrap(err, "domain audit export: write bom failed")
	}
	cw := csv.NewWriter(w)
	if err := cw.Write(csvHeader); err != nil {
		return xerror.Wrap(err, "domain audit export: write csv header failed")
	}
	if err := batchRows(ctx, f, batch, rows, func(row *model.DomainAuditLog) error {
		return cw.Write(csvFields(row))
	}); err != nil {
		return err
	}
	cw.Flush()
	if err := cw.Error(); err != nil {
		return xerror.Wrap(err, "domain audit export: flush csv failed")
	}
	return nil
}

// csvFields 行 → CSV 字段（序与 csvHeader 一一对应：ID,时间,操作人ID,
// 操作账号,来源IP,请求ID,对象类型,对象ID,动作,变更前,变更后。时间列取本地
// 时区 RFC3339——带偏移的秒级时刻，跨时区打开不歧义）。自由文本列经 csvSafe
// 防公式注入；数字列（ID/操作人ID）与时间列（RFC3339 以数字开头）天然无危险
// 首字符，不防护。
func csvFields(r *model.DomainAuditLog) []string {
	return []string{
		strconv.FormatUint(uint64(r.ID), 10),
		r.CreatedAt.Format(time.RFC3339),
		strconv.FormatUint(uint64(r.ActorID), 10),
		csvSafe(r.Account),
		csvSafe(r.IP),
		csvSafe(r.RequestID),
		csvSafe(r.ObjectType),
		csvSafe(r.ObjectID),
		csvSafe(r.ActionType),
		csvSafe(r.Before),
		csvSafe(r.After),
	}
}

// csvSafe CSV 公式注入防护（OWASP「CSV Injection」）：单元格以公式起始字符
// （=、+、-、@、Tab、CR）开头时，Excel/WPS 打开导出文件会当公式执行；业界
// 惯例是前缀 '——Excel 视其为文本标记，该列以文本呈现。
func csvSafe(s string) string {
	if s == "" {
		return s
	}
	switch s[0] {
	case '=', '+', '-', '@', '\t', '\r':
		return "'" + s
	}
	return s
}

// writeJSON 流式写出 JSON 数组（[item,item,...] 不整块缓冲）：合法 JSON 快照
// 原样内嵌、空串 null、非法 JSON 历史字符串安全回退为字符串（整体恒合法）。
func writeJSON(ctx context.Context, w io.Writer, f filter.DomainAuditLog, batch int, rows []*model.DomainAuditLog) error {
	if _, err := w.Write([]byte("[")); err != nil {
		return xerror.Wrap(err, "domain audit export: write json head failed")
	}
	first := true
	if err := batchRows(ctx, f, batch, rows, func(row *model.DomainAuditLog) error {
		b, err := json.Marshal(exportItemOf(row))
		if err != nil {
			return err
		}
		if !first {
			if _, err := w.Write([]byte(",")); err != nil {
				return err
			}
		}
		first = false
		_, err = w.Write(b)
		return err
	}); err != nil {
		return err
	}
	if _, err := w.Write([]byte("]")); err != nil {
		return xerror.Wrap(err, "domain audit export: write json tail failed")
	}
	return nil
}

// exportItem 导出行的 JSON 形态（Before/After 为 RawMessage——内嵌语义见
// rawJSONArg；与检索 Item 的 string 形态各司其职）。
type exportItem struct {
	ID         uint            `json:"id"`
	ActorID    uint            `json:"actorId"`
	Account    string          `json:"account"`
	IP         string          `json:"ip"`
	RequestID  string          `json:"requestId"`
	ActionType string          `json:"actionType"`
	ObjectType string          `json:"objectType"`
	ObjectID   string          `json:"objectId"`
	Before     json.RawMessage `json:"before"`
	After      json.RawMessage `json:"after"`
	CreatedAt  time.Time       `json:"createdAt"`
}

// exportItemOf 行 → 导出 JSON 形态。
func exportItemOf(r *model.DomainAuditLog) exportItem {
	return exportItem{
		ID:         r.ID,
		ActorID:    r.ActorID,
		Account:    r.Account,
		IP:         r.IP,
		RequestID:  r.RequestID,
		ActionType: r.ActionType,
		ObjectType: r.ObjectType,
		ObjectID:   r.ObjectID,
		Before:     rawJSONArg(r.Before),
		After:      rawJSONArg(r.After),
		CreatedAt:  r.CreatedAt,
	}
}

// rawJSONArg JSON 快照原文的内嵌形态：空串编码为 null（事件未带快照）、
// 合法 JSON 原样嵌入（不二次转义）、非法 JSON（历史脏数据）安全回退为
// JSON 字符串（内容不丢、输出整体仍合法）。
func rawJSONArg(s string) json.RawMessage {
	if s == "" {
		return json.RawMessage("null")
	}
	if json.Valid([]byte(s)) {
		return json.RawMessage(s)
	}
	b, err := json.Marshal(s)
	if err != nil {
		return json.RawMessage("null") // 不可达：string 序列化恒成功
	}
	return json.RawMessage(b)
}
