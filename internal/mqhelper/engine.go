// Package mqhelper 之引擎注册表：消费引擎经 RegisterEngine 登记、
// queuer 运行器按 [consumer].engine 查表构造。
// 与 job/command/consumer 的 registry 模式同构；engines.go 为全仓
// 唯一驱动 wiring 点（删引擎 = 删两行 + go mod tidy）。
package mqhelper

import (
	"strings"
	"sync"

	"github.com/gomooth/mq"
	"github.com/gomooth/xerror"
)

// NormalizeEngine 归一引擎名（去首尾空白、转小写）。
// 空值原样返回——是否回退缺省引擎由调用方决定。
func NormalizeEngine(engine string) string {
	return strings.ToLower(strings.TrimSpace(engine))
}

// EngineFactory 引擎构造工厂（闭包绑定配置，返回可启动的消费服务）。
type EngineFactory func() (mq.IConsumeServer, error)

var (
	engineMu       sync.RWMutex
	engineRegistry = map[string]EngineFactory{}
)

// RegisterEngine 登记消费引擎工厂（重复注册 panic：装配错误启动期暴露）。
func RegisterEngine(name string, factory EngineFactory) {
	engineMu.Lock()
	defer engineMu.Unlock()

	if _, dup := engineRegistry[name]; dup {
		panic("mqhelper: duplicate consumer engine registered: " + name)
	}
	engineRegistry[name] = factory
}

// UnregisterEngineForTest 精准反注册一个消费引擎工厂（测试专用：复跑
// 第二迭代重复注册即 panic；只删指定名，包 init 登记的引擎是进程级
// 共享资产；未注册名静默。生产代码禁止调用）。
func UnregisterEngineForTest(name string) {
	engineMu.Lock()
	defer engineMu.Unlock()
	delete(engineRegistry, name)
}

// HasEngine 查询引擎是否已注册（零构造——启动期合法性校验用，避免
// 「校验即构造」弃置实例）。
func HasEngine(name string) bool {
	engineMu.RLock()
	defer engineMu.RUnlock()
	_, ok := engineRegistry[name]
	return ok
}

// BuildEngine 按引擎名构造消费服务（未注册返回 error，不静默空转）。
func BuildEngine(name string) (mq.IConsumeServer, error) {
	engineMu.RLock()
	factory, ok := engineRegistry[name]
	engineMu.RUnlock()

	if !ok {
		return nil, xerror.Errorf("consumer engine not registered: %s", name)
	}
	return factory()
}
