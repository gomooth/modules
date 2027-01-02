// fanout.go 远端扇出：Ship 开启时 New 把基础 handler 包进 fanoutHandler，
// 单条记录双写本地文件与包级 ship 槽。槽由装配层晚挂载（日志管道建好后
// SetShipHandler 挂入，此前只写本地），停机 Release LIFO 先摘除、再由
// 管道侧 flush 尾批。
package logger

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync/atomic"
)

// shipOp 远端重放的派生操作条目：group 非空为 WithGroup，否则为 attrs。
type shipOp struct {
	group string
	attrs []slog.Attr
}

// fanoutHandler 双写 handler：本地恒写（按自身级别门），远端读当前槽。
// 派生实例只追加 ops、不改旧切片——旧派生 logger 不受后续派生影响；远端
// 不在派生期快照，Handle 时按槽当前 handler 现场 replay ops（挂载晚于
// 派生也生效，无代次缓存）。
type fanoutHandler struct {
	local slog.Handler
	ops   []shipOp
}

// shipSlot 远端扇出槽：bootstrap 装配期晚挂载，停机先摘除再 flush 尾批。
// atomic.Value 不能直接存 nil 接口（Store 即 panic），恒存 shipBox 包装。
var shipSlot atomic.Value

// shipBox 槽的存储包装（携带 nil 也是合法状态：未挂载/已摘除）。
type shipBox struct{ h slog.Handler }

// SetShipHandler 设置远端扇出槽（nil = 摘除），并发安全；未挂载时扇出只
// 写本地，行为与未开启扇出一致。
func SetShipHandler(h slog.Handler) {
	shipSlot.Store(shipBox{h: h})
}

// shipHandler 读当前远端槽（从未挂载/已摘除返回 nil）。
func shipHandler() slog.Handler {
	if box, ok := shipSlot.Load().(shipBox); ok {
		return box.h
	}
	return nil
}

// newFanoutHandler 用本地 handler 构建双写 handler（远端槽初始为空）。
func newFanoutHandler(local slog.Handler) *fanoutHandler {
	return &fanoutHandler{local: local}
}

// Enabled 本地或远端任一启用即启用（远端级别门可低于本地级别门）。
func (h *fanoutHandler) Enabled(ctx context.Context, l slog.Level) bool {
	if h.local.Enabled(ctx, l) {
		return true
	}
	if remote := shipHandler(); remote != nil {
		return remote.Enabled(ctx, l)
	}
	return false
}

// Handle 双写单条记录：两端各自先过自己的 Enabled 再发（全局 Enabled 为
// 真不代表两端都达门限），远端按 ops 逐条重放派生操作后发射；两端错误
// 聚合返回，本地落盘不因远端报错中断。
func (h *fanoutHandler) Handle(ctx context.Context, r slog.Record) error {
	var errs []error
	if h.local.Enabled(ctx, r.Level) {
		errs = append(errs, h.local.Handle(ctx, r))
	}
	if remote := shipHandler(); remote != nil && remote.Enabled(ctx, r.Level) {
		errs = append(errs, replay(remote, h.ops).Handle(ctx, r))
	}
	return errors.Join(errs...)
}

// WithAttrs 本地派生 + 记录远端重放条目（attrs 克隆留底——调用方可能
// 复用入参切片）。
func (h *fanoutHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	if len(attrs) == 0 {
		return h
	}
	return &fanoutHandler{
		local: h.local.WithAttrs(attrs),
		ops:   append(slices.Clone(h.ops), shipOp{attrs: slices.Clone(attrs)}),
	}
}

// WithGroup 本地派生 + 记录远端重放条目；空组名返回原实例（slog 契约）。
func (h *fanoutHandler) WithGroup(name string) slog.Handler {
	if name == "" {
		return h
	}
	return &fanoutHandler{
		local: h.local.WithGroup(name),
		ops:   append(slices.Clone(h.ops), shipOp{group: name}),
	}
}

// replay 在远端 handler 上按序重放派生操作（WithGroup/WithAttrs 各自成
// 新实例，与 slog 语义一致）。
func replay(h slog.Handler, ops []shipOp) slog.Handler {
	for _, op := range ops {
		if op.group != "" {
			h = h.WithGroup(op.group)
			continue
		}
		// attrs 每次重放先克隆再交远端——slog 契约允许 handler 留存/改写
		// 入参切片，共享的 op.attrs 底不得被某次 Handle 污染
		h = h.WithAttrs(slices.Clone(op.attrs))
	}
	return h
}
