package testhelper

import (
	"fmt"
	"testing"
)

// PlatformDefect 登记一条模板仓既有、不在本仓修的测试缺陷（CI 环境定向跳过，
// 本地照常跑让缺陷始终可见）。
type PlatformDefect struct {
	ID      string // PD-n
	Summary string
	Ref     string // 模板侧锚：文档节名 / 模板提交 / 模板 issue，不写仓内自含描述
}

// PlatformDefects 平台缺陷登记表：与本仓测试冲突的模板仓既有缺陷逐条登记于此，
// 用例首行 testhelper.SkipPlatformDefect(t, "<id>") 挂跳过。出厂 nil（零条目），
// 使用方按需登记。三条约束：
//   - 只登记模板仓既有、不在本仓修的测试缺陷
//   - 方言专属用例的启用差异走 SkipUnlessDialect 门控，不走此表
//   - 模板修复后删除对应条目与用例首行
var PlatformDefects []PlatformDefect

// SkipPlatformDefect 在 CI 环境跳过引用平台缺陷 id 的用例；本地不跳过，让缺陷
// 始终可见。CI 判定复用 IsCI()。id 未登记属调用笔误，panic 暴露。
func SkipPlatformDefect(t testing.TB, id string) {
	t.Helper()
	skipPlatformDefect(t, IsCI(), id)
}

// skipPlatformDefect ci 由调用方传入（生产路径为 IsCI() 结果、测试用例显式给定），
// 判定与跳过行为解耦，两条路径都可精确驱动。
func skipPlatformDefect(t testing.TB, ci bool, id string) {
	defect, ok := lookupPlatformDefect(id)
	if !ok {
		panic(fmt.Sprintf("testhelper.SkipPlatformDefect: 未登记的平台缺陷 id %s（登记表 testhelper.PlatformDefects）", id))
	}
	if !ci {
		return
	}
	t.Skip(platformDefectSkipReason(defect))
}

// lookupPlatformDefect 按 id 查登记表：未登记 ok=false，由调用方定夺（SkipPlatformDefect panic）。
func lookupPlatformDefect(id string) (PlatformDefect, bool) {
	for _, defect := range PlatformDefects {
		if defect.ID == id {
			return defect, true
		}
	}
	return PlatformDefect{}, false
}

// platformDefectSkipReason 组装跳过信息：id、摘要与引用都在——CI 日志里能直接
// 顺着 Ref 找到模板侧锚，不必翻代码。
func platformDefectSkipReason(defect PlatformDefect) string {
	return fmt.Sprintf("平台缺陷 %s：%s（见 %s）——仅 CI 跳过，本地照常跑让缺陷可见；模板修复后摘除",
		defect.ID, defect.Summary, defect.Ref)
}
