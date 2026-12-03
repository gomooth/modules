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
	"time"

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

	// flagKeep 续期停机控制（kafka 在线标记：TTL 60s + 周期续期——
	// 活进程不假阴、crash 不残留）
	flagKeep chan struct{}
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

	// kafka 引擎标记在线状态：TTL 60s + 每 20s 续期（活进程不假阴；
	// crash 残留由 TTL 自然过期——TTL 是兜底、续期是主径）
	if s.engine == "kafka" {
		online := false
		if err := s.setRunStateFlag(ctx); err != nil {
			slog.Warn("queuer online flag set failed", "err", err)
		} else {
			online = true
			s.flagKeep = make(chan struct{})
			go s.keepRunStateFlag()
		}
		slog.Info("queuer server started", "online", online)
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

	// kafka 引擎清除在线标记（停续期+显删）
	if s.engine == "kafka" && s.svr != nil {
		if s.flagKeep != nil {
			close(s.flagKeep)
		}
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

// consumerFlagTTL kafka 在线标记 TTL：进程 crash 后标记自然过期（无 TTL
// 则永久残留——在线态假阳）；正常停机由 Shutdown 显删（TTL 是兜底非主径）。
const consumerFlagTTL = 60 * time.Second

// consumerFlagKeepStep 在线标记续期间隔（TTL/3：任一周期丢失仍有两周期
// 余量，不假阴）。
const consumerFlagKeepStep = 20 * time.Second

// keepRunStateFlag 周期续期在线标记（挂到 flagKeep 关闭或 ctx 结束）。
func (s *server) keepRunStateFlag() {
	tk := time.NewTicker(consumerFlagKeepStep)
	defer tk.Stop()
	for {
		select {
		case <-s.flagKeep:
			return
		case <-s.ctx.Done():
			return
		case <-tk.C:
			if err := s.setRunStateFlag(s.ctx); err != nil {
				slog.Warn("queuer online flag keep failed", "err", err)
			}
		}
	}
}

func (s *server) setRunStateFlag(ctx context.Context) error {
	client, err := global.RedisClient()
	if err != nil {
		return err
	}
	key := global.GetServerRunningFlagKey("consumer", "queuer")
	return client.Set(ctx, key, 1, consumerFlagTTL).Err()
}

func (s *server) clearRunStateFlag(ctx context.Context) error {
	client, err := global.RedisClient()
	if err != nil {
		return err
	}
	key := global.GetServerRunningFlagKey("consumer", "queuer")
	return client.Del(ctx, key).Err()
}
