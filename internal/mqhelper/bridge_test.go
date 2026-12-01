package mqhelper

import (
	"context"
	"errors"
	"testing"

	"github.com/gomooth/mq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type bridgeCtxKey struct{}

// TestBridgeHandlerPassesMessage FuncHandler 经 BridgeHandler 适配后，
// ctx/topic/payload 正确传入 mq.Message（Data/Queue）。
func TestBridgeHandlerPassesMessage(t *testing.T) {
	var (
		gotCtx context.Context
		gotMsg mq.Message
		calls  int
	)
	h := mq.FuncHandler(func(ctx context.Context, msg mq.Message) error {
		calls++
		gotCtx, gotMsg = ctx, msg
		return nil
	})

	ctx := context.WithValue(context.Background(), bridgeCtxKey{}, "trace-1")
	require.NoError(t, BridgeHandler(h)(ctx, "test-topic", []byte("hello")))

	assert.Equal(t, 1, calls)
	// ctx 同一实例透传（链路 trace_id/span_id 随消费轮次流入 handler）
	assert.Same(t, ctx, gotCtx)
	assert.Equal(t, "trace-1", gotCtx.Value(bridgeCtxKey{}))
	assert.Equal(t, mq.Message{Data: []byte("hello"), Queue: "test-topic"}, gotMsg)
}

// TestBridgeHandlerPropagatesError handler 返回错误时适配层原样透传（不吞不包）。
func TestBridgeHandlerPropagatesError(t *testing.T) {
	sentinel := errors.New("boom")
	h := mq.FuncHandler(func(context.Context, mq.Message) error { return sentinel })

	err := BridgeHandler(h)(context.Background(), "test-topic", []byte("d"))
	require.Error(t, err)
	assert.ErrorIs(t, err, sentinel)
}
