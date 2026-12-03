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

	"github.com/gomooth/framework/app"
	"github.com/gomooth/mq"
	"github.com/gomooth/xerror"

	"server-api/internal/config"
	"server-api/internal/global"
	"server-api/internal/mqhelper"
	"server-api/internal/registry"
	"server-api/internal/store/failedstore"
)

// kafkaEngine 平台运行器里唯一出现的引擎名：只有 kafka 的消费组需要经注册
// 选项透传——redis/rabbitmq/httpsqs 三个驱动对 WithGroup 直接报错拒绝
// （注册参数非法显式报错），不能无条件传。
const kafkaEngine = "kafka"

type server struct {
	engine string
	svr    mq.IConsumeServer
}

func New(context.Context) app.IApp {
	return &server{}
}

// normalizeEngine 引擎名归一：空值默认 redis，忽略大小写与空白。
func normalizeEngine(engine string) string {
	e := mqhelper.NormalizeEngine(engine)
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

	// 引擎合法性先行校验：非法值启动报错，不静默空转（查表零构造——
	// 构造校验会双重建连并弃置首例）
	if !mqhelper.HasEngine(s.engine) {
		return xerror.Errorf("consumer engine not registered: %s", s.engine)
	}

	entries := filterConsumers(s.engine)
	if len(entries) == 0 {
		slog.Info("queuer server no consumer for engine, skip", "engine", s.engine)
		return nil
	}

	// 在构造引擎之前先做纯参数校验，避免校验失败留下半注册的引擎实例
	for _, c := range entries {
		if (c.Handler == nil) == (c.Handle == nil) {
			return xerror.Errorf("queuer consumer %s must register exactly one of Handle / Handler", c.Topic)
		}
	}

	svr, err := mqhelper.BuildEngine(s.engine)
	if err != nil {
		return err
	}

	// registry 的登记项经桥接类型挂到引擎：处理器接口走归一化入口，
	// 死信接口承担重试耗尽后的落库安置（落库结果决定消息是否确认）
	for _, c := range entries {
		opts := []mq.RegisterOption{}
		if s.engine == kafkaEngine && c.Group != "" {
			opts = append(opts, mq.WithGroup(c.Group))
		}
		if err := svr.Register(c.Topic, &consumerHandler{entry: c, engine: s.engine}, opts...); err != nil {
			return xerror.Wrap(err, fmt.Sprintf("queuer register %s failed", c.Topic))
		}
	}

	count := svr.Count()
	slog.Info("queuer server starting", "engine", s.engine, "count", count)

	if err := svr.Start(ctx); nil != err {
		slog.Error("queuer server start error", "engine", s.engine, "err", err)
		return err
	}

	slog.Info("queuer server started")
	s.svr = svr
	return nil
}

func (s *server) Shutdown(ctx context.Context) error {
	defer slog.Info("queuer server stopped", "engine", s.engine)

	if s.svr == nil {
		return nil
	}
	return s.svr.Shutdown(ctx)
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
		Reason:  failedstore.FailureReason(err),
	}); serr != nil {
		slog.ErrorContext(ctx, "queuer failed handler save failed", "err", serr)
	}
}

// msgKafkaGroup 取消息的消费组（非 kafka 引擎返回空）
func msgKafkaGroup(msg mq.Message) string {
	group, _ := msg.KafkaGroup()
	return group
}
