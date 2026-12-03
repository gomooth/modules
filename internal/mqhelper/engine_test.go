package mqhelper

import (
	"context"
	"testing"

	"github.com/gomooth/mq"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// fakeConsumeServer 测试假引擎（实现 IConsumeServer 空壳）。
type fakeConsumeServer struct{}

func (f *fakeConsumeServer) Register(dest string, handler mq.IHandler, opts ...mq.RegisterOption) error {
	return nil
}
func (f *fakeConsumeServer) Start(ctx context.Context) error       { return nil }
func (f *fakeConsumeServer) Shutdown(ctx context.Context) error    { return nil }
func (f *fakeConsumeServer) HealthCheck(ctx context.Context) error { return nil }
func (f *fakeConsumeServer) Count() uint                           { return 0 }

// TestRegisterAndBuild 注册后可按名构造出工厂产出物。
func TestRegisterAndBuild(t *testing.T) {
	t.Cleanup(func() { unregisterEngineForTest("test-engine") })

	RegisterEngine("test-engine", func() (mq.IConsumeServer, error) {
		return &fakeConsumeServer{}, nil
	})

	svr, err := BuildEngine("test-engine")
	require.NoError(t, err)
	assert.IsType(t, &fakeConsumeServer{}, svr)
}

// TestBuildUnknownEngine 未注册引擎返回 error（含引擎名，启动期不静默）。
func TestBuildUnknownEngine(t *testing.T) {
	_, err := BuildEngine("nope-engine")
	require.Error(t, err)
	assert.Contains(t, err.Error(), "nope-engine")
}

// TestRegisterDuplicatePanics 重复注册同名引擎 panic（装配错误启动期暴露）。
func TestRegisterDuplicatePanics(t *testing.T) {
	t.Cleanup(func() { unregisterEngineForTest("dup-engine") })

	RegisterEngine("dup-engine", func() (mq.IConsumeServer, error) {
		return &fakeConsumeServer{}, nil
	})
	assert.Panics(t, func() {
		RegisterEngine("dup-engine", func() (mq.IConsumeServer, error) {
			return &fakeConsumeServer{}, nil
		})
	})
}

// unregisterEngineForTest 委托导出版（单实现）。
func unregisterEngineForTest(name string) {
	UnregisterEngineForTest(name)
}

// TestHasEngineZeroConstruction 注册查询零构造：注册表内查名不出引擎
// 实例（queuer 启动校验用——构造校验曾双重建连弃置一例）。
func TestHasEngineZeroConstruction(t *testing.T) {
	t.Cleanup(func() { UnregisterEngineForTest("has-engine-fake") })

	assert.False(t, HasEngine("has-engine-fake"), "未注册引擎应返回 false")

	RegisterEngine("has-engine-fake", func() (mq.IConsumeServer, error) {
		t.Fatal("HasEngine 查询不得触发构造")
		return nil, nil
	})
	assert.True(t, HasEngine("has-engine-fake"), "已注册引擎应返回 true")

	UnregisterEngineForTest("has-engine-fake")
	assert.False(t, HasEngine("has-engine-fake"), "反注册后应返回 false")
}
