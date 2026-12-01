package telemetry

import (
	"context"
	"errors"
	"net/http"
	"time"

	pkgtelemetry "github.com/gomooth/framework/telemetry"
	"github.com/redis/go-redis/v9"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"
	"gorm.io/gorm"

	"server-api/internal/config"
)

// span 属性键：db.system 取 Dialector 名（sqlite/mysql/...），与
// OTel 语义约定取值对齐；rows/elapsed 为执行结果补充属性。
const (
	attrDbSystem    = "db.system"
	attrDbOperation = "db.operation"
	attrDbRows      = "db.rows"
	attrDbElapsedMs = "db.elapsed_ms"
)

const gormSpanKey = "otel:db:span"

// gormSpanState before/after callback 间经 db.InstanceSet 传递的追踪态
// （键随 statement 指针隔离，同一语句的 after 端可靠取回）。
type gormSpanState struct {
	span  trace.Span
	start time.Time
}

// gormPlugin 实现 gorm.Plugin：SQL 执行 callback 两侧各挂一个钩子，
// 产出 "db <op>" span（query/create/update/delete/raw/row 六类）。
type gormPlugin struct {
	system string // db.Dialector.Name()，span 属性 db.system 值
}

var _ gorm.Plugin = (*gormPlugin)(nil)

// GormPlugin 返回 GORM 链路追踪插件，经 dbutil.WithGORMPlugin 注册、
// Initialize 由 gorm.Open 调用。Trace 未启用或 DbSpan 关闭时返回 nil，
// 调用侧判 nil 跳过装配（WithGORMPlugin 对 nil 本身也是 no-op）。
func GormPlugin() gorm.Plugin {
	cnf := config.Current().App.Trace
	if !cnf.Enabled || !cnf.DbSpan {
		return nil
	}
	return &gormPlugin{}
}

// Name 插件注册名（dbutil 连接装配进 gorm.Config.Plugins 的键）。
func (p *gormPlugin) Name() string { return "otel:db" }

// Initialize 记录方言名并对六类操作各注册 before/after callback。
// 挂点为各类的默认执行 callback（gorm:create/query/update/delete/raw/row）：
// before 起 span、after 收 span；plugin Initialize 晚于 Dialector.Initialize
// （gorm.Open 时序），锚点必然已注册。
func (p *gormPlugin) Initialize(db *gorm.DB) error {
	p.system = db.Dialector.Name()

	cb := db.Callback()
	ops := []struct {
		op     string                                     // span 名后缀与 db.operation 属性值
		before func(name string, fn func(*gorm.DB)) error // 锚定在执行 callback 之前
		after  func(name string, fn func(*gorm.DB)) error // 锚定在执行 callback 之后
	}{
		{"create", cb.Create().Before("gorm:create").Register, cb.Create().After("gorm:create").Register},
		{"query", cb.Query().Before("gorm:query").Register, cb.Query().After("gorm:query").Register},
		{"update", cb.Update().Before("gorm:update").Register, cb.Update().After("gorm:update").Register},
		{"delete", cb.Delete().Before("gorm:delete").Register, cb.Delete().After("gorm:delete").Register},
		{"raw", cb.Raw().Before("gorm:raw").Register, cb.Raw().After("gorm:raw").Register},
		{"row", cb.Row().Before("gorm:row").Register, cb.Row().After("gorm:row").Register},
	}

	for _, o := range ops {
		// callback 名须在 processor 内唯一：before/after 各自命名
		if err := o.before("otel:db:"+o.op+":before", p.before(o.op)); err != nil {
			return err
		}
		if err := o.after("otel:db:"+o.op+":after", p.after()); err != nil {
			return err
		}
	}
	return nil
}

// before 返回操作级 before callback：以 db.Statement.Context 起 span 并写回
// ——SQL 执行（ConnPool.*Context）与 Preload 等子语句都携带 span ctx 成为
// 其子 span；span 与起始时刻存进当前 statement。
func (p *gormPlugin) before(op string) func(*gorm.DB) {
	return func(db *gorm.DB) {
		ctx, span := pkgtelemetry.Tracer("db").Start(
			db.Statement.Context,
			"db "+op,
			trace.WithAttributes(
				attribute.String(attrDbSystem, p.system),
				attribute.String(attrDbOperation, op),
			),
		)
		db.Statement.Context = ctx
		db.InstanceSet(gormSpanKey, &gormSpanState{span: span, start: time.Now()})
	}
}

// after 返回操作级 after callback：补 rows/elapsed 属性后 End span；失败
// SQL 标 Error 状态并记录错误（错误路径 after 照常执行——span 不丢）。
// InstanceGet 未命中或类型不符（非本插件起的语句）时静默跳过。
func (p *gormPlugin) after() func(*gorm.DB) {
	return func(db *gorm.DB) {
		v, ok := db.InstanceGet(gormSpanKey)
		if !ok {
			return
		}
		state, ok := v.(*gormSpanState)
		if !ok || state.span == nil {
			return
		}
		state.span.SetAttributes(
			attribute.Int64(attrDbRows, db.RowsAffected),
			attribute.Int64(attrDbElapsedMs, time.Since(state.start).Milliseconds()),
		)
		// 未命中豁免：gorm.ErrRecordNotFound 与 redis.Nil 同为存在性检查的
		// 正常语义（First 查不到），不标 Error——避免污染错误率视图
		if err := db.Error; err != nil && !errors.Is(err, gorm.ErrRecordNotFound) {
			state.span.RecordError(err)
			state.span.SetStatus(codes.Error, err.Error())
		}
		state.span.End()
	}
}

// redisHook 实现 redis.Hook：仅 ProcessHook 包装命令级 span，Dial 与
// Pipeline 透传 next（连接与批量语义不单独成 span）。
type redisHook struct{}

var _ redis.Hook = redisHook{}

// RedisHook 返回 go-redis 链路追踪 hook，AddHook 装配进 client。Trace
// 未启用或 RedisSpan 关闭时返回 nil，调用侧判 nil 跳过装配。
func RedisHook() redis.Hook {
	cnf := config.Current().App.Trace
	if !cnf.Enabled || !cnf.RedisSpan {
		return nil
	}
	return redisHook{}
}

// DialHook 透传（连接不追踪）。
func (redisHook) DialHook(next redis.DialHook) redis.DialHook { return next }

// ProcessPipelineHook 透传（批量不逐命令追踪，避免 span 膨胀）。
func (redisHook) ProcessPipelineHook(next redis.ProcessPipelineHook) redis.ProcessPipelineHook {
	return next
}

// ProcessHook 每条命令包 "redis <cmd>" span；next 收到的 ctx 携带该 span，
// 下游（含重试/日志）可在同一链路内。命令失败标 Error 状态（redis.Nil
// 是「未命中」正常语义，不标——避免污染错误率视图）。
func (redisHook) ProcessHook(next redis.ProcessHook) redis.ProcessHook {
	return func(ctx context.Context, cmd redis.Cmder) error {
		ctx, span := pkgtelemetry.Tracer("redis").Start(ctx, "redis "+cmd.Name())
		err := next(ctx, cmd)
		if err != nil && !errors.Is(err, redis.Nil) {
			span.RecordError(err)
			span.SetStatus(codes.Error, err.Error())
		}
		span.End()
		return err
	}
}

// InjectTraceHeader 把 ctx 中的链路上下文按 W3C TraceContext（traceparent/
// tracestate）注入 h，供出站 HTTP 调用携带；propagator 由 Init 装配，
// 无 span 的 ctx 为 no-op。
func InjectTraceHeader(ctx context.Context, h http.Header) {
	otel.GetTextMapPropagator().Inject(ctx, propagation.HeaderCarrier(h))
}
