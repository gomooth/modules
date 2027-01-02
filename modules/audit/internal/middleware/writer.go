package middleware

import (
	"context"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"server-api/internal/global"
	"server-api/modules/audit/internal/dao"
	"server-api/modules/audit/internal/model"
)

// SECTION: 异步批量落库 writer

// 异步写参数：channel 缓冲 1024 条；攒批满 64 条或 500ms tick 落一批；
// 缓冲满丢弃并原子计数，每 256 次丢弃告警一条（第 1 次即告警）。
const (
	auditChanBuffer   = 1024
	auditBatchSize    = 64
	auditFlushTick    = 500 * time.Millisecond
	auditDropWarnStep = 256
)

// Writer 异步批量落库器：请求侧 record 非阻塞投递（满即丢弃——审计不阻塞
// 请求），后台攒批写库；flush（释放链）排空 channel 落盘后退出。
type Writer struct {
	ch       chan model.AuditLog
	done     chan struct{} // close 触发排空退出
	exited   chan struct{} // 后台 goroutine 退出信号（flush 等待用）
	closed   sync.Once     // flush 幂等（释放链可能重复调用）
	drops    atomic.Int64
	flushCtx context.Context // flush 写入（close(done) 前）：关停排空路径的落库 ctx
}

// NewWriter 创建异步批量落库器（Start 启动后台攒批落库 goroutine）。
func NewWriter() *Writer {
	return &Writer{
		ch:     make(chan model.AuditLog, auditChanBuffer),
		done:   make(chan struct{}),
		exited: make(chan struct{}),
	}
}

// Start 启动后台攒批落库 goroutine（进程释放排空经 Flush）。
func (w *Writer) Start() {
	go w.run()
}

// Record 请求侧投递：缓冲满即丢弃并计数，丢弃计数每 256 次告警一条
// （第 1 次即告警、此后每 256 次——限日志噪音）。
func (w *Writer) Record(e model.AuditLog) {
	select {
	case w.ch <- e:
	default:
		if n := w.drops.Add(1); n%auditDropWarnStep == 1 {
			slog.Warn("audit writer: channel full, entry dropped", "dropped", n)
		}
	}
}

func (w *Writer) run() {
	defer close(w.exited)

	ticker := time.NewTicker(auditFlushTick)
	defer ticker.Stop()

	batch := make([]model.AuditLog, 0, auditBatchSize)
	for {
		select {
		case e := <-w.ch:
			batch = append(batch, e)
			if len(batch) >= auditBatchSize {
				w.persist(context.Background(), batch)
				batch = batch[:0]
			}
		case <-ticker.C:
			if len(batch) > 0 {
				w.persist(context.Background(), batch)
				batch = batch[:0]
			}
		case <-w.done:
			// 关停：排空 channel 后落最后一批（不丢已入队条目）——落库 ctx 用
			// flush 传入的释放链 ctx（取消/超时→SaveAudits 失败走丢批路径）
			for {
				select {
				case e := <-w.ch:
					batch = append(batch, e)
					if len(batch) >= auditBatchSize {
						w.persist(w.flushCtx, batch)
						batch = batch[:0]
					}
				default:
					w.persist(w.flushCtx, batch)
					return
				}
			}
		}
	}
}

// Flush 进程释放链入口（幂等）：关闭 done 触发后台排空落盘，等待其退出。
// 落库 ctx 用入参（释放链 15s 预算传导至 SaveAudits；取消/超时→SaveAudits
// 失败走既有丢批 error 日志路径——不挂起不 panic，flush 自身恒返回 nil）。
// ctx 经 flushCtx 字段交给 run 的关停排空路径（close(done) 先于其读取，
// channel close 的 happens-before 保证可见性）。
func (w *Writer) Flush(ctx context.Context) error {
	w.closed.Do(func() {
		w.flushCtx = ctx
		close(w.done)
	})
	<-w.exited
	return nil
}

// persist 批量落库：取不到库或写失败即丢批（审计不因落库故障反压/重试堆积），
// 错误日志保留现场。ctx：周期批量路径 Background（行为不变），关停排空路径
// 为 flush 传入的释放链 ctx（取消→SaveAudits 快速失败→丢批）。后台链路无
// 请求 ctx 可传，用非 Context 日志形态。
func (w *Writer) persist(ctx context.Context, entries []model.AuditLog) {
	if len(entries) == 0 {
		return
	}
	// 取连接预检仅运维证据用（丢批必须留日志）；落库经模块 dao（连接在
	// dao 内按 DBName() 获取，取连接失败静默语义见 dao 注释）
	if _, err := global.Database().Get(dao.DBName()); err != nil {
		slog.Error("audit writer: get db failed, drop batch", "count", len(entries), "err", err)
		return
	}
	if err := dao.NewAuditLog().Save(ctx, entries); err != nil {
		slog.Error("audit writer: save batch failed, drop batch", "count", len(entries), "err", err)
	}
}
