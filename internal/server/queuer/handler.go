package queuer

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"runtime/debug"
	"time"

	"github.com/gomooth/mq"
	"github.com/gomooth/mq/logutil"
	"github.com/gomooth/xerror"
	"gorm.io/gorm"

	"server-api/internal/global"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
)

var (
	platformDB = func() (*gorm.DB, error) {
		return global.Database().Get("platform")
	}
	settleRetryInitial = time.Second
	settleRetryMax     = 30 * time.Second
	// 单次安置调用（业务死信调用与单次失败落库）的写超时：只约束单次调用，
	// 重试之间的退避等待仍受消息 ctx 约束。
	settleCallTimeout = 10 * time.Second
)

const settleWarnStep = 4

// consumerHandler 将 registry.Consumer 桥接为引擎处理器与死信处理器：
// mq 内核对实现了死信接口的处理器优先走死信通道，并以 OnDeadLetter 的
// 返回值判定消息是否已安置（返回错误即未安置，引擎不确认）。
type consumerHandler struct {
	entry  registry.Consumer
	engine string // 来源引擎（写入失败记录，重放据此投回原总线）
}

var _ interface {
	mq.IHandler
	mq.DeadLetterHandler
} = (*consumerHandler)(nil)

// Handle 执行业务处理器，将处理器 panic 当作一次处理失败：不转错误则 panic
// 穿透到引擎的消息级 recover（redis 整条队列停摆且不入表，kafka 缺省模式下被静默越过）。
func (h *consumerHandler) Handle(ctx context.Context, msg mq.Message) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = xerror.Errorf("panic: %v (consumer %s)", r, msg.Queue)
			slog.ErrorContext(ctx, "queuer consume handler panic", "topic", msg.Queue, "panic", r, "stack", string(debug.Stack()))
		}
	}()
	if h.entry.Handler != nil {
		return h.entry.Handler.Handle(ctx, msg)
	}
	return h.entry.Handle(ctx, msg.Queue, msg.Data)
}

func (h *consumerHandler) businessDeadLetter() (mq.DeadLetterHandler, bool) {
	if h.entry.Handler == nil {
		return nil, false
	}
	dl, ok := h.entry.Handler.(mq.DeadLetterHandler)
	return dl, ok
}

func (h *consumerHandler) OnDeadLetter(ctx context.Context, msg mq.Message, lastErr error) error {
	if dl, ok := h.businessDeadLetter(); ok {
		dlCtx, dlCancel := context.WithTimeout(context.WithoutCancel(ctx), settleCallTimeout)
		dlErr := callDeadLetter(dlCtx, dl, msg, lastErr)
		dlCancel()
		if dlErr == nil {
			traceCtx, traceCancel := context.WithTimeout(context.WithoutCancel(ctx), settleCallTimeout)
			serr := h.save(traceCtx, msg, lastErr, true)
			traceCancel()
			if serr != nil {
				slog.ErrorContext(ctx, "queuer consumer compensated trace save failed",
					"topic", msg.Queue, "err", serr)
			}
			slog.ErrorContext(ctx, "queuer consumer retries exhausted, compensated by business dead letter",
				"topic", msg.Queue, "err", lastErr)
			return nil
		}
		slog.ErrorContext(ctx, "queuer business dead letter failed, fall back to platform save",
			"topic", msg.Queue, "err", dlErr)
	}
	return h.saveWithRetry(ctx, msg, lastErr)
}

func callDeadLetter(ctx context.Context, dl mq.DeadLetterHandler, msg mq.Message, lastErr error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.ErrorContext(ctx, "queuer business dead letter panic",
				"topic", msg.Queue, "panic", r, "stack", string(debug.Stack()))
			err = xerror.Errorf("panic: %v (business dead letter %s)", r, msg.Queue)
		}
	}()
	return dl.OnDeadLetter(ctx, msg, lastErr)
}

// saveWithRetry 平台落库失败时不立即返回错误，而是就地指数退避重试直到成功
// 或消息上下文取消：kafka 缺省同步模式下立即返回错误只保证当下不提交，分区
// 继续消费后该条会被越过且重启不重投；redis 则会重新执行处理器整轮。就地重试
// 让各引擎在失败表不可用时表现一致（都不丢、处理器不重复执行）。
// 单次写入用不受取消影响的上下文，重试等待受消息 ctx 约束（停机取消时返回错误、
// 引擎不确认该消息）。
func (h *consumerHandler) saveWithRetry(ctx context.Context, msg mq.Message, lastErr error) error {
	abort := func(saveErr error) error {
		slog.ErrorContext(ctx, "queuer consumer settle aborted by shutdown, message not confirmed",
			"topic", msg.Queue, "err", saveErr, "ctx_err", ctx.Err())
		return errors.Join(ctx.Err(), saveErr)
	}

	delay := settleRetryInitial
	var saveErr error
	for attempt := 1; ; attempt++ {
		// 首次写入保留在无取消上下文下完成安置的机会；重试轮次在落库前先判取消，
		// 避免等待期间 select 选中定时器分支而 ctx 已取消时再多试一次。
		if attempt > 1 && ctx.Err() != nil {
			return abort(saveErr)
		}

		saveCtx, saveCancel := context.WithTimeout(context.WithoutCancel(ctx), settleCallTimeout)
		saveErr = h.save(saveCtx, msg, lastErr, false)
		saveCancel()
		if saveErr == nil {
			slog.ErrorContext(ctx, "queuer consumer retries exhausted, failure saved",
				"topic", msg.Queue, "err", lastErr, "save_attempts", attempt)
			return nil
		}
		if ctx.Err() != nil {
			return abort(saveErr)
		}

		if logutil.ShouldEmit("queuer settle save failed: "+msg.Queue, settleWarnStep) {
			slog.WarnContext(ctx, "queuer consumer settle save failed, retrying",
				"topic", msg.Queue, "err", saveErr, "attempt", attempt, "next_retry", delay)
		}

		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return abort(saveErr)
		case <-timer.C:
			delay = min(delay*2, settleRetryMax)
		}
	}
}

// save 写入平台失败记录：取不到库或写入失败均返回错误，调用方不得把「没写进去」当成已安置。
func (h *consumerHandler) save(ctx context.Context, msg mq.Message, lastErr error, compensated bool) error {
	db, err := platformDB()
	if err != nil {
		return err
	}

	payloadBytes, _ := json.Marshal(xerror.ParsePayload(lastErr))
	in := failedstore.ListenerFailure{
		Engine:  h.engine,
		Group:   msgKafkaGroup(msg),
		Topic:   msg.Queue,
		Msg:     string(msg.Data),
		Payload: string(payloadBytes),
		Reason:  failedstore.FailureReason(lastErr),
	}
	if compensated {
		return failedstore.SaveListenerFailureCompensated(ctx, db, in)
	}
	return failedstore.SaveListenerFailure(ctx, db, in)
}
