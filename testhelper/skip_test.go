package testhelper

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestSkipPlatformDefectSkipsOnlyInCI ci 判真：引用已登记缺陷的用例被跳过，
// 且跳过信息含缺陷摘要与引用。t.Skip 即刻 Goexit——跳过与否的断言落在父层
// （子测试的 *testing.T 捕获后查 Skipped()）；信息内容经 skipSpy 桩承接 Skip 实参验证。
// 用例不引用真实缺陷 id：登记表出厂 nil，真实条目随缺陷修复增删，探针条目测试内
// 临时登记、结束复位。
func TestSkipPlatformDefectSkipsOnlyInCI(t *testing.T) {
	withTempDefect(t)

	var child *testing.T
	t.Run("ci 判真即跳过", func(t *testing.T) {
		child = t
		skipPlatformDefect(t, true, "PD-TEST")
	})
	require.NotNil(t, child, "子测试应已执行")
	assert.True(t, child.Skipped(), "CI 判真应跳过引用平台缺陷的用例")

	t.Run("跳过信息含缺陷摘要与引用", func(t *testing.T) {
		spy := &skipSpy{}
		skipPlatformDefect(spy, true, "PD-TEST")

		defect, ok := lookupPlatformDefect("PD-TEST")
		require.True(t, ok, "PD-TEST 应在登记表里")
		require.Len(t, spy.skipped, 1, "应恰好一次 Skip")
		msg := fmt.Sprint(spy.skipped[0]...)
		assert.Contains(t, msg, defect.Summary, "跳过信息应含缺陷摘要")
		assert.Contains(t, msg, defect.Ref, "跳过信息应含缺陷引用")
	})
}

// TestSkipPlatformDefectRunsLocally ci 判假（本地跑）：用例照常执行不跳过，
// 让缺陷在本地始终可见。断言放父层（套用上方「父层捕获子测试」模式）：若 skip
// 逻辑回归成「本地也跳过」，Goexit 只终止子测试，本断言照跑——症状是 FAIL
// 而非越过断言的静默 SKIP。
func TestSkipPlatformDefectRunsLocally(t *testing.T) {
	withTempDefect(t)

	var child *testing.T
	t.Run("ci 判假不跳过", func(t *testing.T) {
		child = t
		skipPlatformDefect(t, false, "PD-TEST")
	})
	require.NotNil(t, child, "子测试应已执行")
	assert.False(t, child.Skipped(), "本地跑（ci 判假）不跳过，缺陷始终可见")
}

// TestSkipPlatformDefectPanicsOnUnknownID 未登记的 id 属调用笔误：panic 暴露，
// 信息带出错的 id。登记表显式置 nil（出厂形态，零条目），任意 id 均未登记。
func TestSkipPlatformDefectPanicsOnUnknownID(t *testing.T) {
	saved := PlatformDefects
	PlatformDefects = nil
	t.Cleanup(func() { PlatformDefects = saved })

	defer func() {
		r := recover()
		require.NotNil(t, r, "未登记的 id 应 panic 而非静默返回")
		assert.Contains(t, fmt.Sprint(r), "PD-404", "panic 信息应带出错的 id")
	}()
	skipPlatformDefect(t, true, "PD-404")
	t.Fatal("应 panic，不应执行到这里")
}

// withTempDefect 测试内临时登记一条探针缺陷、用例结束复位登记表：真实条目随
// 缺陷修复增删，用例与之解耦。
func withTempDefect(t *testing.T) {
	t.Helper()
	saved := PlatformDefects
	PlatformDefects = []PlatformDefect{{ID: "PD-TEST", Summary: "探针摘要", Ref: "模板文档节名"}}
	t.Cleanup(func() { PlatformDefects = saved })
}

// skipSpy 捕获 Skip 实参的最小 testing.TB 桩：按调用序逐次追加（覆盖写会在
// 多次 Skip 时静默丢掉首次实参）；嵌入接口其余方法不实现（生命周期内只被
// skipPlatformDefect 调 Helper 与 Skip，其余方法不可触）。
type skipSpy struct {
	testing.TB
	skipped [][]any
}

func (s *skipSpy) Helper() {}

func (s *skipSpy) Skip(args ...any) { s.skipped = append(s.skipped, args) }
