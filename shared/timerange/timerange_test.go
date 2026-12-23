package timerange_test

import (
	"testing"
	"time"

	"github.com/gomooth/xerror"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"server-api/shared/ecode"
	"server-api/shared/timerange"
)

// TestParseStart 下界解析：三格式本地时区原样解析、恒闭边界；date-only 不做
// 含当日语义（那是上界 end 的专属）；非法写法报 10001。期望值按 time.Local
// 构造，不依赖宿主机时区。
func TestParseStart(t *testing.T) {
	day := time.Date(2026, 12, 13, 0, 0, 0, 0, time.Local)

	t.Run("date-only 原样零点闭边界", func(t *testing.T) {
		got, err := timerange.ParseStart("2026-12-13")
		require.NoError(t, err)
		assert.True(t, got.Equal(day), "date-only start 应为当日零点，got %v", got)
	})

	t.Run("带时刻解析", func(t *testing.T) {
		got, err := timerange.ParseStart("2026-12-13 10:30:00")
		require.NoError(t, err)
		assert.True(t, got.Equal(time.Date(2026, 12, 13, 10, 30, 0, 0, time.Local)))
	})

	t.Run("RFC3339 带偏移按绝对时刻解析", func(t *testing.T) {
		cst := time.FixedZone("CST", 8*3600)
		got, err := timerange.ParseStart("2026-12-13T10:30:00+08:00")
		require.NoError(t, err)
		assert.True(t, got.Equal(time.Date(2026, 12, 13, 10, 30, 0, 0, cst)),
			"RFC3339 的偏移应被采纳为同一绝对时刻，got %v", got)
	})

	t.Run("非法写法报 10001", func(t *testing.T) {
		_, err := timerange.ParseStart("2026/12/01")
		require.Error(t, err)
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "应报 10001，got %v", err)
	})
}

// TestParseEnd 上界解析：date-only 次日零点开边界（含当日整天、亚秒行也命中），
// 带时刻与 RFC3339 闭边界；非法写法报 10001。
func TestParseEnd(t *testing.T) {
	t.Run("date-only 次日零点开边界", func(t *testing.T) {
		got, exclusive, err := timerange.ParseEnd("2026-12-13")
		require.NoError(t, err)
		want := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)
		assert.True(t, got.Equal(want), "date-only end 应解析为次日零点，got %v", got)
		assert.True(t, exclusive, "date-only end 应为开边界")
	})

	t.Run("带时刻闭边界", func(t *testing.T) {
		got, exclusive, err := timerange.ParseEnd("2026-12-13 10:30:00")
		require.NoError(t, err)
		assert.True(t, got.Equal(time.Date(2026, 12, 13, 10, 30, 0, 0, time.Local)))
		assert.False(t, exclusive, "带时刻 end 恒闭边界")
	})

	t.Run("RFC3339 闭边界", func(t *testing.T) {
		got, exclusive, err := timerange.ParseEnd("2026-12-13T23:59:59Z")
		require.NoError(t, err)
		assert.True(t, got.Equal(time.Date(2026, 12, 13, 23, 59, 59, 0, time.UTC)))
		assert.False(t, exclusive)
	})

	t.Run("非法写法报 10001", func(t *testing.T) {
		_, _, err := timerange.ParseEnd("not-a-time")
		require.Error(t, err)
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "应报 10001，got %v", err)
	})
}

// TestParseEndRFC3339KeepsClosedInterval RFC3339 的 end 不做含当日语义：保持
// 闭边界，时刻按字符串自身偏移解析（写几点就是几点，不换算本地日界）。
func TestParseEndRFC3339KeepsClosedInterval(t *testing.T) {
	cst := time.FixedZone("CST", 8*3600)
	got, exclusive, err := timerange.ParseEnd("2026-12-20T23:59:59+08:00")
	require.NoError(t, err)
	assert.False(t, exclusive, "RFC3339 end 保持闭区间")
	assert.True(t, got.Equal(time.Date(2026, 12, 20, 23, 59, 59, 0, cst)),
		"时刻应按字符串偏移解析，got %v", got)
}

// TestCheckOrder 区间先后校验：闭区间按 start > end 判、开边界按 start >= end
// 判（date-only 的次日零点与 start 同刻即拦）；任一端缺省放行；越界报 10001。
func TestCheckOrder(t *testing.T) {
	// endExclusiveAt：date-only "2026-12-13" 的解析产物（次日零点开边界）
	endExclusiveAt := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)
	// endClosedAt：带时刻的显式上界（闭区间形态）
	endClosedAt := time.Date(2026, 12, 13, 23, 59, 59, 0, time.Local)
	startDay := time.Date(2026, 12, 10, 0, 0, 0, 0, time.Local)

	t.Run("缺端放行", func(t *testing.T) {
		assert.NoError(t, timerange.CheckOrder(nil, nil, false))
		assert.NoError(t, timerange.CheckOrder(&startDay, nil, false))
		assert.NoError(t, timerange.CheckOrder(nil, &endExclusiveAt, true))
	})

	t.Run("闭区间 start>end 拦", func(t *testing.T) {
		nextDay := time.Date(2026, 12, 14, 0, 0, 0, 0, time.Local)
		err := timerange.CheckOrder(&nextDay, &endClosedAt, false)
		require.Error(t, err)
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest))
	})

	t.Run("闭区间 start==end 放行", func(t *testing.T) {
		assert.NoError(t, timerange.CheckOrder(&endClosedAt, &endClosedAt, false))
	})

	t.Run("开边界 start 落在被查日 23:00 放行", func(t *testing.T) {
		late := time.Date(2026, 12, 13, 23, 0, 0, 0, time.Local)
		assert.NoError(t, timerange.CheckOrder(&late, &endExclusiveAt, true),
			"开边界界内时刻不应被判倒序")
	})

	t.Run("开边界 start==end（次日零点）拦", func(t *testing.T) {
		err := timerange.CheckOrder(&endExclusiveAt, &endExclusiveAt, true)
		require.Error(t, err)
		assert.True(t, xerror.IsXCode(err, ecode.ErrorBadRequest), "开边界 end 与 start 同刻即拦，got %v", err)
	})

	t.Run("start<end 两形态放行", func(t *testing.T) {
		assert.NoError(t, timerange.CheckOrder(&startDay, &endClosedAt, false))
		assert.NoError(t, timerange.CheckOrder(&startDay, &endExclusiveAt, true))
	})
}
