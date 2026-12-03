package lang

import (
	"os"
	"testing"

	"server-api/testhelper"
)

// TestMain 仅在测试进程退出前收尾隔离基建，不做前置 setup。
//
// 本包是「纯单测 + 少量带库用例」的混合包：带库用例在各自用例内惰性调用
// testhelper.SetupTestWithDB()（失败即逐条 Skip，保证纯单测在 -short 档与
// 无库环境照常运行），因此不采用 testhelper.RunMain 的包级前置 setup 形态。
// 退出前统一调用 testhelper.Cleanup() 负责释放全局单例并回收派生库/派生
// sqlite 文件；当本进程未有任意用例触发过 setup 时，Cleanup() 无害。
func TestMain(m *testing.M) {
	code := m.Run()
	testhelper.Cleanup()
	os.Exit(code)
}
