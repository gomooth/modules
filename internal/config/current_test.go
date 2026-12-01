package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestCurrentBeforeLoad 验证 Load/Swap 之前 Current() 返回非 nil 零值配置。
func TestCurrentBeforeLoad(t *testing.T) {
	c := Current()
	require.NotNil(t, c)
	assert.Empty(t, c.App.Env)
}

// TestConcurrentSwapAndRead 验证 Swap 与并发读之间无数据竞争（-race 下运行）。
// 历史缺陷：热重载是无锁整体覆盖，69 处读点构成 data race。
func TestConcurrentSwapAndRead(t *testing.T) {
	a := &ProjectConfig{}
	a.App.Env = "env-a"
	b := &ProjectConfig{}
	b.App.Env = "env-b"

	Swap(a)

	done := make(chan struct{})
	for range 10 {
		go func() {
			for range 1000 {
				_ = Current().App.Env
			}
			done <- struct{}{}
		}()
	}

	for range 100 {
		Swap(a)
		Swap(b)
	}
	for range 10 {
		<-done
	}

	assert.Equal(t, "env-b", Current().App.Env)
}

// TestSwapAtomicity 验证读端看到的配置结构体始终完整（旧值或新值，不撕裂）。
func TestSwapAtomicity(t *testing.T) {
	x := &ProjectConfig{}
	x.App.ID = "full-a"
	y := &ProjectConfig{}
	y.App.ID = "full-b"

	Swap(x)
	stop := make(chan struct{})
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				if id := Current().App.ID; id != "full-a" && id != "full-b" {
					t.Errorf("torn read: %q", id)
					return
				}
			}
		}
	}()

	for range 10000 {
		Swap(x)
		Swap(y)
	}
	close(stop)
}
