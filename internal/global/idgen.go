package global

import (
	"sync"

	"github.com/gomooth/utils/idgen"
)

var (
	idgenMu sync.RWMutex
	_idGen  *idgen.Snowflake
)

// InitIDGen 初始化全局 ID 生成器（bootstrap 配置加载后调用；越界报错
// =启动期 fail-fast）。幂等：重复调用覆盖既有实例。
// 多实例部署必须各配不同 idgen_worker_id（同 ID 双实例序列独立必撞）；
// 单进程形态缺省 0 合法。正确性要求进程恰一实例——生成器本身无库级
// 全局态（utils 构造形态），进程单例经本组件持有（Locker 同款定位）。
func InitIDGen(workerID int64) error {
	g, err := idgen.NewSnowflake(workerID)
	if err != nil {
		return err
	}

	idgenMu.Lock()
	_idGen = g
	idgenMu.Unlock()
	return nil
}

// IDGen 全局 ID 生成器（无 disabled 态：缺省 worker 0 恒可构造；bootstrap
// 恒初始化，未初始化返回 nil 属装配异常，调用方视 panic 语义）。
func IDGen() *idgen.Snowflake {
	idgenMu.RLock()
	defer idgenMu.RUnlock()
	return _idGen
}

// ResetIDGenForTest 复位全局 ID 生成器（测试专用）。
func ResetIDGenForTest() {
	idgenMu.Lock()
	_idGen = nil
	idgenMu.Unlock()
}
