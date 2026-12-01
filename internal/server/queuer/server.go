// Package queuer 消费者运行器：消费引擎由 [consumer].engine 配置决定，
// 经 engines.go 注册表查表构造（未注册/不支持启动报错，不静默空转，
// ；驱动 import 收敛于 engines.go 唯一 wiring 点），
// 消费者经 registry 装配清单登记，按引擎过滤后挂载。
package queuer

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"

	"github.com/gomooth/framework/app"
	"github.com/gomooth/mq"
	"github.com/gomooth/xerror"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
)

type server struct {
	ctx    context.Context
	engine string
	svr    mq.IConsumeServer
}

func New(ctx context.Context) app.IApp {
	return &server{ctx: ctx}
}

// normalizeEngine 引擎名归一：空值默认 redis，忽略大小写与空白。
func normalizeEngine(engine string) string {
	e := strings.ToLower(strings.TrimSpace(engine))
	if e == "" {
		return "redis"
	}
	return e
}

// filterConsumers 取指定引擎的消费者登记项。
func filterConsumers(engine string) []registry.Consumer {
	all := registry.Consumers()
	out := make([]registry.Consumer, 0, len(all))
	for _, c := range all {
		if normalizeEngine(c.Engine) == engine {
			out = append(out, c)
		}
	}
	return out
}

func (s *server) Start(ctx context.Context) error {
	s.engine = normalizeEngine(config.Current().Consumer.Engine)

	// 引擎合法性先行校验：非法值启动报错，不静默空转
	if _, err := mqhelper.BuildEngine(s.engine); err != nil {
		return err
	}

	entries := filterConsumers(s.engine)
	if len(entries) == 0 {
		slog.Info("queuer server no consumer for engine, skip", "engine", s.engine)
		return nil
	}

	svr, err := mqhelper.BuildEngine(s.engine)
	if err != nil {
		return err
	}

	// registry 的归一化 Handle 桥接回引擎的 IHandler 形态
	// （消费打点已退役归 mq 仓：topic/group/outcome 维度随消费引擎自带）
	for _, c := range entries {
		handle := c.Handle
		opts := []mq.RegisterOption{}
		if s.engine == "kafka" && c.Group != "" {
			opts = append(opts, mq.WithGroup(c.Group))
		}
		if err := svr.Register(c.Topic, mq.FuncHandler(func(ctx context.Context, msg mq.Message) error {
			return handle(ctx, msg.Queue, msg.Data)
		}), opts...); err != nil {
			return xerror.Wrap(err, fmt.Sprintf("queuer register %s failed", c.Topic))
		}
	}

	count := svr.Count()
	slog.Info("queuer server starting", "engine", s.engine, "count", count)

	if err := svr.Start(ctx); nil != err {
		slog.Error("queuer server start error", "engine", s.engine, "err", err)
		return err
	}

	// kafka 引擎标记在线状态
	if s.engine == "kafka" {
		slog.Info("queuer server started", "online", s.setRunStateFlag(ctx) == nil)
	} else {
		slog.Info("queuer server started")
	}
	s.svr = svr
	return nil
}

func (s *server) Shutdown(ctx context.Context) error {
	defer slog.Info("queuer server stopped", "engine", s.engine)

	if s.svr != nil {
		if err := s.svr.Shutdown(ctx); err != nil {
			return err
		}
	}

	// 释放消息生产者（原 consumer app 的释放职责随迁：懒构造于首次使用，
	// 消费运行器关闭时统一收口）
	if err := mqhelper.ShutdownProducer(ctx); err != nil {
		slog.Error("queuer release producer failed", "err", err)
	}

	// kafka 引擎清除在线标记
	if s.engine == "kafka" && s.svr != nil {
		s.clearRunStateFlag(ctx)
	}

	return nil
}

// failedHandler 消费失败落库（failedstore 设施）
func failedHandler(ctx context.Context, msg mq.Message, err error) {
	db, derr := global.Database().Get("platform")
	if derr != nil {
		slog.ErrorContext(ctx, "queuer failed handler get db failed", "err", derr)
		return
	}

	payloadBytes, _ := json.Marshal(xerror.ParsePayload(err))
	if serr := failedstore.SaveListenerFailure(ctx, db, failedstore.ListenerFailure{
		Group:   msgKafkaGroup(msg),
		Topic:   msg.Queue,
		Msg:     string(msg.Data),
		Payload: string(payloadBytes),
		Reason:  xerror.StackTrace(err),
	}); serr != nil {
		slog.ErrorContext(ctx, "queuer failed handler save failed", "err", serr)
	}
}

// msgKafkaGroup 取消息的消费组（非 kafka 引擎返回空）
func msgKafkaGroup(msg mq.Message) string {
	group, _ := msg.KafkaGroup()
	return group
}

func (s *server) setRunStateFlag(ctx context.Context) error {
	client, err := global.RedisClient()
	if err != nil {
		return err
	}
	key := global.GetServerRunningFlagKey("consumer", "queuer")
	return client.Set(ctx, key, 1, 0).Err()
}

func (s *server) clearRunStateFlag(ctx context.Context) error {
	client, err := global.RedisClient()
	if err != nil {
		return err
	}
	key := global.GetServerRunningFlagKey("consumer", "queuer")
	return client.Del(ctx, key).Err()
}
