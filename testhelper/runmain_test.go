package testhelper

import (
	"bytes"
	"errors"
	"log"
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

// TestRunMainSkipPath 验证 setup 失败走既有 skip 语义：
// 退出码 0（跳过整包而非视为失败）、不跑测试、不清理（未初始化即无资源可释放），
// 且日志消息携带包名与错误详情（保留「哪个包 skip 了」的可诊断性）。
func TestRunMainSkipPath(t *testing.T) {
	var buf bytes.Buffer
	log.SetOutput(&buf)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	var ranTests, ranCleanup bool
	code := runMain(
		func() int { ranTests = true; return 2 },
		func() error { return errors.New("db unavailable") },
		func() { ranCleanup = true },
		"modules/account",
	)

	assert.Equal(t, 0, code, "setup 失败应返回退出码 0（skip 语义，而非失败）")
	assert.False(t, ranTests, "skip 时不应跑测试")
	assert.False(t, ranCleanup, "skip 时不应清理")
	assert.Contains(t, buf.String(), "skip modules/account tests")
	assert.Contains(t, buf.String(), "db unavailable")
}

// TestRunMainNormalPath 验证成功路径的清理顺序与退出码透传：
// setup → 跑测试 → cleanup，退出码为测试结果码。
func TestRunMainNormalPath(t *testing.T) {
	var order []string
	code := runMain(
		func() int { order = append(order, "run"); return 7 },
		func() error { order = append(order, "setup"); return nil },
		func() { order = append(order, "cleanup") },
		"modules/example",
	)

	assert.Equal(t, 7, code, "退出码应透传测试结果")
	assert.Equal(t, []string{"setup", "run", "cleanup"}, order, "顺序应为 setup → 跑测试 → 清理")
}

// throughCallerPackage 模拟 RunMain 的调用位置，构造 callerPackage 的
// 栈深契约帧链（帧0=callerPackage、帧1=RunMain 位置、帧2=调用方）。
func throughCallerPackage() string { return callerPackage() }

// TestCallerPackageDerivesCallerImportPath 验证包名推导：
// 从调用方函数全名剥掉函数名与模块前缀，得到导入路径（帧2=本测试函数）。
func TestCallerPackageDerivesCallerImportPath(t *testing.T) {
	got := throughCallerPackage()

	assert.Equal(t, "testhelper", got, "应剥掉模块前缀只留导入路径")
}
