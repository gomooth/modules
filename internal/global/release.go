package global

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"sync"
)

// 资源回收注册中心
//
// 设计：各基础设施组件（Redis/Cache/Locker/DB/遥测 等）在初始化成功后
// 调用 RegisterRelease 注册自己的回收函数。进程退出时由 boot 层统一调用
// Release，按 LIFO 顺序释放（后注册的先释放，符合"上层先关"直觉），
// 避免连接泄漏和消息丢失。
//
// 释放函数必须是幂等的（多次调用不 panic），实现时应用 sync.Once 或 nil 置位保护。

var (
	releaseMu          sync.Mutex
	releaseHooks       []func(ctx context.Context) error // 设施级（LIFO）
	moduleReleaseHooks []func(ctx context.Context) error // 模块级（注册序）
	released           bool
)

// RegisterRelease 注册一个设施资源回收钩子（Redis/Cache/DB/遥测 等
// 基础设施；消息生产者不经此处——由 mqhelper.ShutdownProducer 在运行器
// 全停之后、设施释放之前单独关闭）。在进程退出时按 LIFO 顺序调用（后注册的先释放，符合"上层
// 先关"直觉）。重复注册同一函数会被追加（调用方自行去重）。
// 在 Release 之后调用属于生命周期倒置的编程错误，将 panic。
func RegisterRelease(fn func(ctx context.Context) error) {
	registerRelease(&releaseHooks, fn)
}

// RegisterModuleRelease 注册一个模块级回收钩子（modules 清单经 mooth
// 生成物调用）：Release 时按注册序先于设施级执行——模块收尾可能在
// Release 里碰 DB/Redis（flush/落库），须在基础设施关闭前完成。
// 曾经模块与设施同链 LIFO：模块注册早于 initialize（挂 DB/Redis 之前）
// 导致模块排到设施之后释放（时序倒挂，依赖模块 Release 全 no-op 免疫）。
// 在 Release 之后调用属于生命周期倒置的编程错误，将 panic。
// 旧 mooth 生成物仍调 RegisterRelease（编译兼容，倒挂无害——no-op 免疫）。
func RegisterModuleRelease(fn func(ctx context.Context) error) {
	registerRelease(&moduleReleaseHooks, fn)
}

func registerRelease(target *[]func(ctx context.Context) error, fn func(ctx context.Context) error) {
	if fn == nil {
		return
	}
	releaseMu.Lock()
	defer releaseMu.Unlock()
	if released {
		panic("global: RegisterRelease called after Release (lifecycle inversion)")
	}
	*target = append(*target, fn)
}

// Release 释放所有已注册的资源，按 LIFO 顺序执行。
// 幂等：多次调用只真正执行一次。返回所有钩子的聚合错误。
func Release(ctx context.Context) error {
	releaseMu.Lock()
	if released {
		releaseMu.Unlock()
		return nil
	}
	released = true
	hooks := releaseHooks
	modules := moduleReleaseHooks
	releaseHooks = nil
	moduleReleaseHooks = nil
	releaseMu.Unlock()

	var errs []error
	// 模块级先（注册序）：模块收尾可能碰 DB/Redis，须在设施关闭前执行
	for _, hook := range modules {
		if err := hook(ctx); err != nil {
			slog.Error("module release hook failed", "err", err)
			errs = append(errs, err)
		}
	}
	// 设施级 LIFO：后注册的先释放（通常是上层资源，如遥测；底层 db/redis 最后关）
	for _, hook := range slices.Backward(hooks) {
		if err := hook(ctx); err != nil {
			slog.Error("release hook failed", "err", err)
			errs = append(errs, err)
		}
	}
	if len(errs) == 0 {
		slog.Info("platform resources released", "hooks", len(hooks)+len(modules))
	}
	return errors.Join(errs...)
}

// ResetForTest 复位 Release 生命周期全局态（测试专用：进程内复跑/
// 跨用例重置——`go test -count=2` 的第二迭代与外部包用例依赖；
// 生产代码禁止调用）。
func ResetForTest() {
	releaseMu.Lock()
	defer releaseMu.Unlock()
	releaseHooks = nil
	moduleReleaseHooks = nil
	released = false
	_redisManagerReleaseRegistered = false
}
