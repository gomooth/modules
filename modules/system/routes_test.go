package system

import (
	"os"
	"path/filepath"
	"sort"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"

	"server-api/modules/system/adminapi"
	"server-api/modules/system/openapi"
	"server-api/testhelper"
)

// routeTable 构建面路由表（path → 升序 method 列表）。
func routeTable(t *testing.T, register func(*gin.Engine)) map[string][]string {
	t.Helper()
	gin.SetMode(gin.TestMode)
	router := gin.New()
	register(router)
	out := map[string][]string{}
	for _, r := range router.Routes() {
		out[r.Path] = append(out[r.Path], r.Method)
	}
	for _, ms := range out {
		sort.Strings(ms)
	}
	return out
}

// TestOpenAPIRouteTable 开放面路由表（零值配置下 openapi 域名隔离：URL 无端口段）。
func TestOpenAPIRouteTable(t *testing.T) {
	assert.Equal(t, map[string][]string{
		"/system/ping":          {"GET"},
		"/system/times/current": {"GET"},
	}, routeTable(t, openapi.Register))
}

// TestAdminAPIRouteTable 管理端面路由表（admin 缺省路径隔离：URL 带 /admin 段）。
func TestAdminAPIRouteTable(t *testing.T) {
	assert.Equal(t, map[string][]string{
		"/admin/system/ping":             {"GET"},
		"/admin/system/versions/current": {"GET"},
	}, routeTable(t, adminapi.Register))
}

// TestSystemReadmeDeclaresEcodeSegment README 号段声明守护：mooth 的号段扫描
// 要求 modules/ 下每个模块的 README 首部都有 ecode 声明，缺声明会令后续
// mooth new-module 全仓报错（system 无 internal/ecode 目录，声明仅占段）。
// 路径经 testhelper.FindProjectRoot 锚根——不依赖包目录 CWD（包内未来加
// TestMain 的 chdir 也不会破坏本断言）。
func TestSystemReadmeDeclaresEcodeSegment(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	if err != nil {
		t.Fatalf("定位项目根失败: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "modules", "system", "README.md"))
	if err != nil {
		t.Fatalf("读取模块 README 失败: %v", err)
	}
	assert.Regexp(t, `(?m)^ecode:\s*13xxx\s*$`, string(data), "README 首部须含 ecode: 13xxx 号段声明")
}
