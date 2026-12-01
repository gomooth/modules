package core

import (
	"context"

	"github.com/gomooth/xerror"

	"server-api/internal/mqhelper"
)

// NOTE: 新发送函数加在此处之前

// PublishTest 生产范本：经平台生产者（mqhelper 懒构造单例）向 TopicTest 发一条
// 消息（xerror.Wrap 错误包装示范；调用方容错处理——生产失败不阻断业务，
// 见 example-simple 命令闭包的调用示范）。
func PublishTest(ctx context.Context, data []byte) error {
	producer, err := mqhelper.GetProducer()
	if err != nil {
		return xerror.Wrap(err, "example publish test: get producer failed")
	}
	return xerror.Wrap(producer.Produce(ctx, TopicTest, data), "example publish test: produce failed")
}
