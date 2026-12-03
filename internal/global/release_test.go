package global

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestRelease_LIFOOrder(t *testing.T) {
	// 用例前置复位 + t.Cleanup 后置复位：每例都以 Release() 收尾会把包级
	// released 态泄漏给后续（外部包 global_test 的）用例——其 InitDataBase
	// 走 RegisterRelease 即触发 lifecycle inversion panic
	ResetForTest()
	t.Cleanup(ResetForTest)

	var order []int
	var mu sync.Mutex

	RegisterRelease(func(ctx context.Context) error {
		mu.Lock()
		order = append(order, 1)
		mu.Unlock()
		return nil
	})
	RegisterRelease(func(ctx context.Context) error {
		mu.Lock()
		order = append(order, 2)
		mu.Unlock()
		return nil
	})
	RegisterRelease(func(ctx context.Context) error {
		mu.Lock()
		order = append(order, 3)
		mu.Unlock()
		return nil
	})

	if err := Release(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	want := []int{3, 2, 1}
	for i, v := range want {
		if order[i] != v {
			t.Fatalf("LIFO order mismatch at %d: got %v, want %v", i, order, want)
		}
	}
}

func TestRelease_Idempotent(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)

	calls := 0
	RegisterRelease(func(ctx context.Context) error {
		calls++
		return nil
	})

	_ = Release(context.Background())
	_ = Release(context.Background())
	_ = Release(context.Background())

	if calls != 1 {
		t.Fatalf("hook should run once, got %d", calls)
	}
}

func TestRelease_AggregatesErrors(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)

	errA := errors.New("a")
	errB := errors.New("b")

	RegisterRelease(func(ctx context.Context) error { return errA })
	RegisterRelease(func(ctx context.Context) error { return errB })

	// LIFO: B 后注册先返回
	err := Release(context.Background())
	if err == nil {
		t.Fatal("expected aggregated error, got nil")
	}

	if !errors.Is(err, errA) {
		t.Errorf("error should contain errA: %v", err)
	}
	if !errors.Is(err, errB) {
		t.Errorf("error should contain errB: %v", err)
	}
}

func TestRegisterRelease_NilNoop(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)

	RegisterRelease(nil)

	if err := Release(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestRegisterRelease_AfterReleasePanics(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)

	RegisterRelease(func(ctx context.Context) error { return nil })
	if err := Release(context.Background()); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	defer func() {
		if r := recover(); r == nil {
			t.Error("expected panic when RegisterRelease called after Release")
		}
	}()
	RegisterRelease(func(ctx context.Context) error { return nil })
}

// TestModuleReleaseRunsBeforeInfra 两级释放语义：模块级（注册序）先于
// 设施级（LIFO）——模块 Release 可能在收尾时碰 DB/Redis（flush/落库），
// 须在基础设施关闭前执行；曾经与设施同链 LIFO 导致挂链时序倒挂（模块
// 排最后、晚于 DB/Redis 关闭）。
func TestModuleReleaseRunsBeforeInfra(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)

	var mu sync.Mutex
	var order []string
	record := func(name string) func(context.Context) error {
		return func(context.Context) error {
			mu.Lock()
			defer mu.Unlock()
			order = append(order, name)
			return nil
		}
	}

	RegisterRelease(record("infra-early"))    // 设施：先注册（LIFO 排最后释放）
	RegisterModuleRelease(record("module-a")) // 模块：注册序
	RegisterModuleRelease(record("module-b"))
	RegisterRelease(record("infra-late")) // 设施：后注册（LIFO 先释放）

	require.NoError(t, Release(context.Background()))
	require.Equal(t, []string{"module-a", "module-b", "infra-late", "infra-early"}, order,
		"释放序：模块级（注册序）→ 设施级（LIFO）")
}

// TestModuleReleaseLifecycleInversion 模块级注册同样受生命周期倒置防护。
func TestModuleReleaseLifecycleInversion(t *testing.T) {
	ResetForTest()
	t.Cleanup(ResetForTest)
	require.NoError(t, Release(context.Background()))
	require.Panics(t, func() { RegisterModuleRelease(func(context.Context) error { return nil }) },
		"Release 之后注册模块级钩子应 panic（生命周期倒置）")
}
