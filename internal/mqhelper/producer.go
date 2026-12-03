// Package mqhelper 之生产者注册表：业务生产者按 [producer].engine 显式
// 必填（无缺省——防存量 kafka 部署静默切引擎）经 GetProducer 懒构造单例；
// replay 用的按引擎生产者经 EngineProducer 每次新构造（消费方在哪条总线
// 就投回哪条，与 [producer].engine 独立）。驱动 wiring 收敛在
// internal/server/queuer/engines.go 唯一点（本包零驱动 import）。
package mqhelper

import (
	"context"
	"errors"
	"sync"

	"github.com/gomooth/mq"
	"github.com/gomooth/xerror"

	"server-api/internal/global"
)

// ErrProducerNotConfigured producer 未配置（engine 缺失）哨兵
// （冒烟测试经 errors.Is 判定走环境门控 skip）。
var ErrProducerNotConfigured = errors.New("mq producer not configured")

// ProducerFactory 生产者构造工厂（闭包绑定配置）。
type ProducerFactory func() (mq.IProducer, error)

var (
	producerMu       sync.Mutex
	producerRegistry = map[string]ProducerFactory{}
	producer         mq.IProducer
	producerShutdown bool
)

// RegisterProducer 登记生产者工厂（重复注册 panic：装配错误启动期暴露）。
func RegisterProducer(name string, factory ProducerFactory) {
	producerMu.Lock()
	defer producerMu.Unlock()

	if _, dup := producerRegistry[name]; dup {
		panic("mqhelper: duplicate producer engine registered: " + name)
	}
	producerRegistry[name] = factory
}

// UnregisterProducerForTest 精准反注册一个生产者工厂并复位懒构造单例
// （测试专用：复跑第二迭代重复注册即 panic、上一迭代 shutdown 后
// 单例残留即 "mq producer is shut down"。只删指定名——包 init 登记
// 的引擎工厂是进程级共享资产（如 queuer engines.go 的 redis），全表
// 清空会炸后续用例；未注册名静默。不关停存活单例——调用方需先
// ShutdownProducer（httpserver 用例 LIFO 先例）。生产代码禁止调用）。
func UnregisterProducerForTest(name string) {
	producerMu.Lock()
	defer producerMu.Unlock()
	delete(producerRegistry, name)
	producer = nil
	producerShutdown = false
}

// producerFactoryFor 查表（未注册返回 error）。
func producerFactoryFor(engine string) (ProducerFactory, error) {
	producerMu.Lock()
	factory, ok := producerRegistry[engine]
	producerMu.Unlock()

	if !ok {
		return nil, xerror.Errorf("producer engine not registered: %s", engine)
	}
	return factory, nil
}

// GetProducer 返回业务生产者单例（按 [producer].engine 懒构造；
// engine 未配置返回 ErrProducerNotConfigured，已关闭后调用返回 error）。
// 由 bootstrap 在全部运行器停止后统一收口释放（不注册 global.RegisterRelease）。
func GetProducer() (mq.IProducer, error) {
	engine := NormalizeEngine(global.Config().Producer.Engine)
	if engine == "" {
		return nil, ErrProducerNotConfigured
	}

	producerMu.Lock()
	defer producerMu.Unlock()

	if producerShutdown {
		return nil, errors.New("mq producer is shut down")
	}
	if producer != nil {
		return producer, nil
	}

	factory, ok := producerRegistry[engine]
	if !ok {
		return nil, xerror.Errorf("producer engine not registered: %s", engine)
	}

	p, ferr := factory()
	if ferr != nil {
		return nil, ferr
	}
	// 懒 Start（平台收口生命周期：连接型驱动建连；业务方拿到即可 Produce）
	if serr := p.Start(context.Background()); serr != nil {
		return nil, xerror.Wrap(serr, "mq producer start failed")
	}
	producer = p
	return producer, nil
}

// EngineProducer 按指定引擎构造生产者（replay 命令用：每次新构造不缓存，
// 与 GetProducer 单例互不复用；未注册引擎返回 error）。
func EngineProducer(engine string) (mq.IProducer, error) {
	engine = NormalizeEngine(engine)
	if engine == "" {
		return nil, ErrProducerNotConfigured
	}
	factory, err := producerFactoryFor(engine)
	if err != nil {
		return nil, err
	}
	return factory()
}

// ShutdownProducer 关闭业务生产者单例（幂等；运行器全停之后、设施释放之前调用）。
func ShutdownProducer(ctx context.Context) error {
	producerMu.Lock()
	defer producerMu.Unlock()

	if producerShutdown {
		return nil
	}
	producerShutdown = true
	if producer == nil {
		return nil
	}
	return producer.Shutdown(ctx)
}
