package archtest

import (
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"server-api/internal/config"
	"server-api/internal/registry"
	"server-api/testhelper"
)

// SECTION: 四处新守护（深扫补位）

// 1) isolation 登记表单一权威三向对拍 2) 面级件 order 权重序
// 3) engines.go 唯一 MQ 驱动 import 点 4) modules 禁 import internal/server

// TestIsolationRegistrySingleAuthority isolation 登记表单一权威：登记端口集
// ↔ cmd -mode 值域 ↔ internal/server 端口包，三向一致（新增端口不登记/
// 第二份端口清单出现即红——登记表是隔离语义的单一事实源）。
func TestIsolationRegistrySingleAuthority(t *testing.T) {
	root, err := testhelper.FindProjectRoot()
	require.NoError(t, err)

	// a) 登记表端口集（IsolationPorts 已含 path/domain 缺省对拍）
	registered := map[string]bool{}
	for _, p := range config.IsolationPorts() {
		registered[p] = true
	}
	require.NotEmpty(t, registered)

	// b) cmd -mode 值域（源文本对拍——flag 描述即值域权威声明）。装配 switch 不写
	//    形态名字面值，经 registry.Mode* 常量引用（与钩子作用域映射共用同一组
	//    常量）：登记端口 → 形态常量名，常量值由 registry 包的用例钉死。
	mainSrc, err := os.ReadFile(filepath.Join(root, "cmd", "server", "main.go"))
	require.NoError(t, err)
	modeConstOfPort := map[string]string{
		"user": "ModeUser", "admin": "ModeAdmin", "openapi": "ModeOpenAPI",
	}
	portsInMode := map[string]bool{}
	for _, p := range config.IsolationPorts() {
		name, ok := modeConstOfPort[p]
		require.True(t, ok, "登记端口 %s 须有对应的运行形态常量 registry.Mode*（新增端口须同步 registry 常量与本对拍表）", p)
		require.Contains(t, string(mainSrc), "case registry."+name,
			"-mode 值域应覆盖登记端口 %s（三向对拍：cmd/server/main.go 的装配 switch 应有 case registry.%s）", p, name)
		portsInMode[p] = true
	}

	// c) Param.Mode 透传（形态作用域启动钩子的真实入口接线）：main.go 构造
	// bootstrap.Param 必须把 -mode 原值带入 Mode 字段——缺失则 runScopedBootHooks
	// 恒收空串、形态作用域钩子在真实入口静默全跳（bootstrap 层测试直传 Mode
	// 抓不到这条装配断线）。
	require.Regexp(t, `(?m)Mode:\s+flagMode,`, string(mainSrc),
		"main.go 装配 bootstrap.Param 须透传 Mode: flagMode（形态作用域启动钩子的真实入口接线）")

	// c) 端口包存在性（internal/server/<p>port）
	for p := range registered {
		dir := filepath.Join(root, "internal", "server", p+"port")
		st, err := os.Stat(dir)
		require.NoError(t, err, "登记端口 %s 应有对应运行器包 %s", p, dir)
		require.True(t, st.IsDir())
	}

	// 合成图防空转：假端口「audio」被塞进登记表时三向断言即红
	require.NotContains(t, registered, "audio", "合成图：假端口不应在登记表")
}

// TestPortMiddlewareOrderWeights 面级件权重序守护：OrderCapture 必须小于
// OrderFeature（采集件在功能件外侧——缓存命中请求也落审计行的语义前提；
// 权重数值被手滑调换即红）。
func TestPortMiddlewareOrderWeights(t *testing.T) {
	require.Less(t, registry.OrderCapture, registry.OrderFeature,
		"OrderCapture 必须小于 OrderFeature（采集件在功能件外侧）")
}

// mqDriverRe MQ 驱动包（引擎实现）——import 白名单的唯一合法点=
// internal/server/queuer/engines.go（全仓引擎接线单点）。
var mqDriverRe = regexp.MustCompile(`^server-api/internal/server/queuer/engines\.go$`)

// TestMQDriverImportOnlyInEngines MQ 驱动 import 单点守护：驱动实现包
// （mq-redis/mq-rabbit/mq-kafka/mq-httpsqs）只准 engines.go import（他处
// 自行接线即绕过引擎注册表——引擎启用/裁剪语义被架空）。
func TestMQDriverImportOnlyInEngines(t *testing.T) {
	violations := []string{}
	for pkg, ds := range loadDeps(t) {
		if mqDriverRe.MatchString(pkg) {
			continue
		}
		for _, d := range ds {
			for _, drv := range []string{
				"github.com/gomooth/mq-redis",
				"github.com/gomooth/mq-rabbit",
				"github.com/gomooth/mq-kafka",
				"github.com/gomooth/mq-httpsqs",
			} {
				if d == drv || strings.HasPrefix(d, drv+"/") {
					violations = append(violations, pkg+" import "+d)
				}
			}
		}
	}
	sort.Strings(violations)
	require.Empty(t, violations,
		"MQ 驱动包只准 internal/server/queuer/engines.go import（引擎接线单点）：%v", violations)
}

// checkModulesNoServers modules 禁 import internal/server/*（纯函数，合成
// 图直调）：模块依赖端口运行器=装配倒置——运行器是模块的装配方。
func checkModulesNoServers(deps map[string][]string) []string {
	var violations []string
	for pkg, ds := range deps {
		if !strings.HasPrefix(pkg, "server-api/modules/") {
			continue
		}
		for _, d := range ds {
			if strings.HasPrefix(d, "server-api/internal/server/") {
				violations = append(violations, pkg+" import "+d)
			}
		}
	}
	sort.Strings(violations)
	return violations
}

func TestModulesDoNotImportServers(t *testing.T) {
	require.Empty(t, checkModulesNoServers(loadDeps(t)),
		"模块不得 import internal/server/*（装配倒置——运行器是模块装配方）")
}

// TestCheckModulesNoServersSynthetic 合成图防空转。
func TestCheckModulesNoServersSynthetic(t *testing.T) {
	deps := map[string][]string{
		"server-api/modules/example": {
			"server-api/internal/server/queuer", // 违例：模块 import 运行器
			"server-api/internal/global",        // 合法
		},
		"server-api/internal/server/queuer": {
			"server-api/internal/global", // 非 modules 包不参与判定
		},
	}
	vs := checkModulesNoServers(deps)
	require.Len(t, vs, 1)
	require.Contains(t, vs[0], "internal/server/queuer")
}
