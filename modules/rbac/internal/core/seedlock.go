package core

import (
	"context"
	"errors"
	"log/slog"
	"sync"

	"github.com/gomooth/locker"
)

// ErrSeedLockOccupied 默认数据种子互斥锁被他持（另一实例正在种）。
var ErrSeedLockOccupied = errors.New("rbac default seed is already running")

// seedLockKey 默认数据种子互斥锁键（跨进程互斥粒度=种子钩子本体；与权限点
// 同步锁分键——种子内嵌的同步另取同步锁，同键会自锁）。
const seedLockKey = "rbac:seed-defaults"

// procSeedMu locker 未启用时的进程内兜底互斥。与 procSyncMu 必须分锁：种子
// 持本锁期间内嵌调用 SyncPermissions（取 procSyncMu），共用一把会自等死锁。
var procSeedMu sync.Mutex

// AcquireSeedLock 默认数据种子互斥锁获取（形态同 acquireSyncLock）：locker
// 可用走分布式 TryLock（被他持返回 ErrSeedLockOccupied；基础设施故障原样
// 上抛——无论哪种都无法保证互斥时不写库）；未启用降级进程内互斥并告警。
// 锁实例经 syncLockerFn 取（与同步锁共用测试注入缝）。返回解锁闭包（调用方 defer）。
func AcquireSeedLock(ctx context.Context) (func(), error) {
	lk, err := syncLockerFn()
	if err != nil {
		slog.WarnContext(ctx, "rbac: locker 未启用，默认数据种子降级为进程内互斥（多实例部署需启用 locker）", "err", err)
		procSeedMu.Lock()
		return func() { procSeedMu.Unlock() }, nil
	}
	if err := lk.TryLock(ctx, seedLockKey); err != nil {
		if errors.Is(err, locker.ErrLockOccupied) {
			return nil, errors.Join(ErrSeedLockOccupied, err)
		}
		return nil, err
	}
	// 解锁不用调用方 ctx：种子完成时 ctx 已取消不得连坐解锁
	return func() { _ = lk.UnLock(context.WithoutCancel(ctx), seedLockKey) }, nil
}
