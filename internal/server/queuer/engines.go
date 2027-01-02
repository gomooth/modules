// engines.go 全仓唯一 MQ 驱动 wiring 点：
// 消费与生产引擎经 mqhelper.RegisterEngine/RegisterProducer 登记，
// queuer 运行器按 [consumer].engine 查表构造（注册表与 job/command/
// consumer 的 registry 模式同构）。删引擎 = 删对应注册块 + go mod tidy；
// 本文件之外（含 server.go 与 mqhelper）零驱动 import。
package queuer

import (
	"github.com/gomooth/mq"
	mqredis "github.com/gomooth/mq-redis"
	goredis "github.com/redis/go-redis/v9"

	"server-api/internal/config"
	"server-api/internal/mqhelper"
)

func init() {
	// FailedHandler 统一注入（ 用户拍板：失败可见性对称，
	// 失败自此写 failed_listener 行；后续引擎注册块同此注入）。
	mqhelper.RegisterEngine("redis", func() (mq.IConsumeServer, error) {
		rc := config.Current().Consumer.Redis
		return mqredis.NewEngine(mqredis.EngineConfig{
			Addr:          rc.Addr,
			Password:      rc.Password,
			DB:            rc.DB,
			FailedHandler: failedHandler,
		})
	})

	// NOTE: 新消费引擎注册块加在此处之前

}

// 生产侧注册（[producer].engine 显式必填——mqhelper 守门；构造面归各驱动仓，
// 单例/选择/生命周期归平台 mqhelper， 用户拍板）。
func init() {
	mqhelper.RegisterProducer("redis", func() (mq.IProducer, error) {
		pc := config.Current().Producer.Redis
		// 库号与密码必须经连接选项透传：mq-redis 的 NewProducer 只读
		// ProducerConfig.Addr，Password/DB 字段不生效——不透传即恒连 DB 0 且不带
		// 认证，与上方按配置取库的消费引擎不同库，消息静默丢失且无报错
		// （对照：消费引擎由 NewEngine 内部完成同款透传）。
		return mqredis.NewProducer(mqredis.ProducerConfig{
			Addr:     pc.Addr,
			Password: pc.Password,
			DB:       pc.DB,
		}, mqredis.WithProducerRedisConfig(&goredis.Options{
			Addr:     pc.Addr,
			Password: pc.Password,
			DB:       pc.DB,
		}))
	})

	// NOTE: 新生产引擎注册块加在此处之前

}
