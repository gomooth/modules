// Package mqhelper 之消费桥：mq.IHandler 与 registry 归一化 Handle 签名
// （ctx, topic, payload）的适配半——模块登记消费者时用，模块不再各自复制
// 局部适配函数（上收平台，2026-11-28 裁决）。桥的反向半
// （registry→mq.IHandler，mq.FuncHandler 包裹）在 queuer 挂载处，两半归平台。
package mqhelper

import (
	"context"

	"github.com/gomooth/mq"
)

// BridgeHandler 将 mq.IHandler 适配为 registry.Consumer.Handle 的归一化签名
// （ctx, topic, payload）。
func BridgeHandler(h mq.IHandler) func(ctx context.Context, topic string, payload []byte) error {
	return func(ctx context.Context, topic string, payload []byte) error {
		return h.Handle(ctx, mq.Message{Data: payload, Queue: topic})
	}
}
