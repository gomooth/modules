package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

// registry 为进程级状态：各测试使用独立端口/名称，互不串扰。

func TestRoutesOrderPerPort(t *testing.T) {
	// 复位注册表：复跑（-count=2）注册累积会炸数量断言
	t.Cleanup(ResetForTest)
	var order []string
	RegisterRoutes("test-user", func(r *gin.Engine) { order = append(order, "a") })
	RegisterRoutes("test-user", func(r *gin.Engine) { order = append(order, "b") })
	RegisterRoutes("test-admin", func(r *gin.Engine) { order = append(order, "c") })

	mounts := Routes("test-user")
	require.Len(t, mounts, 2)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	for _, m := range mounts {
		m(r)
	}
	assert.Equal(t, []string{"a", "b"}, order, "挂载顺序 = 注册顺序")
	assert.Len(t, Routes("test-admin"), 1)
	assert.Empty(t, Routes("test-none"), "未注册端口返回空")
}

func TestCommandRegisterAndDuplicate(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)
	RegisterCommand(Command{Name: "test-cmd", Run: func(ctx context.Context, args map[string]string) error {
		return nil
	}})
	// 重名注册：warn 跳过（沿用现状语义）
	RegisterCommand(Command{Name: "test-cmd", Run: func(ctx context.Context, args map[string]string) error {
		return nil
	}})

	got, ok := CommandByName("test-cmd")
	assert.True(t, ok)
	require.NotNil(t, got.Run)

	_, ok = CommandByName("test-missing")
	assert.False(t, ok)
}

func TestJobsAndConsumersRoundtrip(t *testing.T) {
	// 复位注册表：复跑（-count=2）注册累积会炸数量断言
	t.Cleanup(ResetForTest)
	RegisterJob(Job{Name: "test-job", Spec: "*/1 * * * *", Run: func(ctx context.Context) error {
		return nil
	}})
	jobs := Jobs()
	require.Len(t, jobs, 1)
	assert.Equal(t, "*/1 * * * *", jobs[0].Spec)

	RegisterConsumer(Consumer{
		Engine: "redis",
		Topic:  "test-topic",
		Group:  "test-group",
		Handle: func(ctx context.Context, topic string, payload []byte) error { return nil },
	})
	consumers := Consumers()
	require.Len(t, consumers, 1)
	assert.Equal(t, "redis", consumers[0].Engine)
	assert.Equal(t, "test-topic", consumers[0].Topic)
}

// TestMigrationRegistration 验证迁移钩子注册与执行顺序（迁移所有权分布式）。
func TestMigrationRegistration(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)
	RegisterMigration(func(ctx context.Context) error { return nil })
	RegisterMigration(func(ctx context.Context) error { return nil })

	var order []string
	RegisterMigration(func(ctx context.Context) error { order = append(order, "a"); return nil })
	RegisterMigration(func(ctx context.Context) error { order = append(order, "b"); return nil })

	for _, fn := range Migrations() {
		if err := fn(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	// 后注册的两个按序执行
	if len(order) != 2 || order[0] != "a" || order[1] != "b" {
		t.Fatalf("迁移钩子应按注册顺序执行: %v", order)
	}
}

func TestPortMiddlewaresOrderPerPort(t *testing.T) {
	// 复位注册表：复跑（-count=2）注册累积会炸数量断言
	t.Cleanup(ResetForTest)
	var calls []string
	RegisterPortMiddleware("test-fw-user", OrderFeature, func() []gin.HandlerFunc {
		calls = append(calls, "a")
		return []gin.HandlerFunc{func(c *gin.Context) {}}
	})
	RegisterPortMiddleware("test-fw-user", OrderFeature, func() []gin.HandlerFunc {
		calls = append(calls, "b")
		return nil // enabled=false 语义：返回 nil 不挂载
	})

	factories := PortMiddlewares("test-fw-user")
	require.Len(t, factories, 2)

	gin.SetMode(gin.TestMode)
	r := gin.New()
	mounted := 0
	for _, f := range factories {
		if chain := f(); chain != nil {
			r.Use(chain...)
			mounted++
		}
	}
	assert.Equal(t, []string{"a", "b"}, calls, "取用顺序 = 注册顺序")
	assert.Equal(t, 1, mounted, "nil 返回的 factory 不挂载")
	assert.Empty(t, PortMiddlewares("test-fw-none"), "未注册端口返回空")
}

// TestPortMiddlewareOrder 面级件顺序契约：按（order, 注册序）稳定排序——
// 采集层（OrderCapture）必须外置于功能层（OrderFeature），同 order 保持
// 注册序。工厂调用时登记自身序号，按 PortMiddlewares 返回序逐一调用断言。
func TestPortMiddlewareOrder(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)
	var seq []int
	factory := func(id int) func() []gin.HandlerFunc {
		return func() []gin.HandlerFunc {
			seq = append(seq, id)
			return nil
		}
	}

	// 独立端口避免污染其他用例（PortOpenAPI 当前零注册）
	RegisterPortMiddleware(PortOpenAPI, OrderFeature, factory(1))
	RegisterPortMiddleware(PortOpenAPI, OrderCapture, factory(2))
	RegisterPortMiddleware(PortOpenAPI, OrderFeature, factory(3))

	for _, f := range PortMiddlewares(PortOpenAPI) {
		f() // 调用登记序号（返回 nil=禁用语义，与挂载无副作用）
	}
	want := []int{2, 1, 3}
	if len(seq) != len(want) {
		t.Fatalf("工厂调用序 want %v got %v", want, seq)
	}
	for i := range want {
		if seq[i] != want[i] {
			t.Fatalf("工厂调用序 want %v got %v", want, seq)
		}
	}
}

// mustTestContext 建可执行的测试上下文（角色校验件直接执行夹具）。
func mustTestContext(t *testing.T) *gin.Context {
	t.Helper()
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	return c
}

// TestAdminRoleChecksAppendInOrder 管理端守卫角色段登记位：默认态无登记、
// 多次登记按序追加（不覆盖）、取用顺序 = 注册顺序、返回切片是副本、
// Reset 后回默认（出厂走 WithRole 枚举校验）。
func TestAdminRoleChecksAppendInOrder(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)

	var order []string
	factory := func(name string) func() gin.HandlerFunc {
		return func() gin.HandlerFunc {
			return func(c *gin.Context) { order = append(order, name) }
		}
	}

	assert.Empty(t, AdminRoleChecks(), "默认态无登记（出厂走 WithRole 枚举校验）")

	RegisterAdminRoleCheck(factory("a"))
	RegisterAdminRoleCheck(nil)
	RegisterAdminRoleCheck(factory("b"))

	got := AdminRoleChecks()
	require.Len(t, got, 2, "两次登记都保留（追加，不覆盖）")
	for _, f := range got {
		f()(mustTestContext(t))
	}
	assert.Equal(t, []string{"a", "b"}, order, "取用顺序 = 注册顺序")

	// 返回切片是副本：改写取回值不回写注册表
	got[0] = nil
	again := AdminRoleChecks()
	require.Len(t, again, 2)
	assert.NotNil(t, again[0], "返回切片是副本，改动不回写注册表")

	ResetForTest()
	assert.Empty(t, AdminRoleChecks(), "复位后应回默认")
}

// TestAdminLoginGatesAppendInOrder 管理端登录资格闸登记位：默认态无登记、
// 多次登记按序追加（不覆盖）、取用顺序 = 注册顺序、返回切片是副本、
// Reset 后回默认。返回值契约：true=准许签发 admin JWT，false=拒绝
// （fail-secure：实现方查库失败按 false 折叠——契约注释见
// RegisterAdminLoginGate）。
func TestAdminLoginGatesAppendInOrder(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)

	assert.Empty(t, AdminLoginGates(), "默认态无登记（出厂走 genre 超管判定）")

	RegisterAdminLoginGate(func(ctx context.Context, userID uint) bool { return true })
	RegisterAdminLoginGate(nil)
	RegisterAdminLoginGate(func(ctx context.Context, userID uint) bool { return userID == 7 })

	got := AdminLoginGates()
	require.Len(t, got, 2, "两次登记都保留（追加，不覆盖）")
	assert.True(t, got[0](context.Background(), 1), "取用顺序 = 注册顺序")
	assert.False(t, got[1](context.Background(), 1), "取用顺序 = 注册顺序")

	// 返回切片是副本：改写取回值不回写注册表
	got[0] = nil
	again := AdminLoginGates()
	require.Len(t, again, 2)
	assert.NotNil(t, again[0], "返回切片是副本，改动不回写注册表")

	ResetForTest()
	assert.Empty(t, AdminLoginGates(), "复位后应回默认")
}

// TestAdminSectionResetAcrossIterations 注入位的复跑形态：连续 Reset+登记
// 两轮，登记项互不累积（count=2 守护的包内对拍形态）。
func TestAdminSectionResetAcrossIterations(t *testing.T) {
	t.Cleanup(ResetForTest)

	for i := 0; i < 2; i++ {
		ResetForTest()
		assert.Empty(t, AdminRoleChecks(), "第 %d 轮复位后角色段应回默认", i+1)
		assert.Empty(t, AdminLoginGates(), "第 %d 轮复位后登录闸应回默认", i+1)

		RegisterAdminRoleCheck(func() gin.HandlerFunc { return func(c *gin.Context) {} })
		RegisterAdminLoginGate(func(ctx context.Context, userID uint) bool { return false })

		assert.Len(t, AdminRoleChecks(), 1, "第 %d 轮注册后角色段可取回", i+1)
		assert.Len(t, AdminLoginGates(), 1, "第 %d 轮注册后登录闸可取回", i+1)
	}
}

// TestBootHooksScopedFiltersByScope 形态作用域启动钩子按 scope 精确过滤：
// admin 与 consumer 各登记一个钩子后，各自 scope 只取到自己的钩子（函数值
// 不可比较——经行为标记断言取到的是谁）、未登记的 scope 返回空、ResetForTest
// 后清空（复跑迭代不累积）。
func TestBootHooksScopedFiltersByScope(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)

	var adminHits, consumerHits int
	RegisterBootHookScoped("admin", func(ctx context.Context) error {
		adminHits++
		return nil
	})
	RegisterBootHookScoped("consumer", func(ctx context.Context) error {
		consumerHits++
		return nil
	})

	adminHooks := BootHooksScoped("admin")
	require.Len(t, adminHooks, 1, "admin scope 只含 admin 钩子")
	require.NoError(t, adminHooks[0](context.Background()))
	assert.Equal(t, 1, adminHits, "admin scope 取到的应是 admin 钩子")
	assert.Zero(t, consumerHits, "admin scope 不应含 consumer 钩子")

	consumerHooks := BootHooksScoped("consumer")
	require.Len(t, consumerHooks, 1, "consumer scope 只含 consumer 钩子")
	require.NoError(t, consumerHooks[0](context.Background()))
	assert.Equal(t, 1, consumerHits, "consumer scope 取到的应是 consumer 钩子")
	assert.Equal(t, 1, adminHits, "consumer scope 不应含 admin 钩子")

	assert.Empty(t, BootHooksScoped("user"), "未登记的 scope 返回空")

	ResetForTest()
	assert.Empty(t, BootHooksScoped("admin"), "复位后 admin scope 应为空")
	assert.Empty(t, BootHooksScoped("consumer"), "复位后 consumer scope 应为空")
}

// TestRegisterBootHookScopedIgnoresInvalid 形态作用域钩子的非法登记项不入列：
// nil 钩子、空 scope 直接返回——空 scope 不对应任何运行形态（没有任何 -mode
// 会映射出空串作用域），入列即永不出队的死登记；nil 钩子执行期才 panic，都应
// 挡在登记处。
func TestRegisterBootHookScopedIgnoresInvalid(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)

	RegisterBootHookScoped("admin", nil)
	RegisterBootHookScoped("", func(ctx context.Context) error { return nil })

	assert.Empty(t, BootHooksScoped("admin"), "nil 钩子不应入列")
	assert.Empty(t, BootHooksScoped(""), "空 scope 不应入列")
}

// TestModeAndScopeConstants 运行形态名与形态作用域常量是 -mode 的对外契约：命令行
// 取值、部署脚本与 compose 的 command 都写字面值，单形态名与其钩子作用域同值——
// 常量值被改动即静默破坏既有部署，钉死。
func TestModeAndScopeConstants(t *testing.T) {
	assert.Equal(t, "user", ScopeUser)
	assert.Equal(t, "admin", ScopeAdmin)
	assert.Equal(t, "openapi", ScopeOpenAPI)
	assert.Equal(t, "cronjob", ScopeCronjob)
	assert.Equal(t, "consumer", ScopeConsumer)

	assert.Equal(t, "all", ModeAll)
	assert.Equal(t, "worker", ModeWorker)
	assert.Equal(t, "cmd", ModeCmd)
	assert.Equal(t, "command", ModeCommand)
	assert.Equal(t, "cron", ModeCron)
	assert.Equal(t, "job", ModeJob)

	// 单形态名 = 其作用域名
	assert.Equal(t, ScopeUser, ModeUser)
	assert.Equal(t, ScopeAdmin, ModeAdmin)
	assert.Equal(t, ScopeOpenAPI, ModeOpenAPI)
	assert.Equal(t, ScopeCronjob, ModeCronjob)
	assert.Equal(t, ScopeConsumer, ModeConsumer)
}

// TestRegisterAdminRoleHookRejectsIncomplete 管理端默认角色钩子的完整性闸：
// IsSuper 必填，缺失的钩子（零值、仅带可选能力）不登记，也不得顶掉在册
// 完整钩子（覆盖语义只认完整实现）。
func TestRegisterAdminRoleHookRejectsIncomplete(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)
	RegisterAdminRoleHook(AdminRoleHook{}) // IsSuper 缺失
	RegisterAdminRoleHook(AdminRoleHook{CheckDefaultRole: func(context.Context, uint) (bool, error) { return true, nil }})
	_, ok := AdminRoleHookFunc()
	assert.False(t, ok, "IsSuper 缺失的钩子不得登记")

	// 在册完整钩子不被后登记的不完整钩子顶掉
	RegisterAdminRoleHook(AdminRoleHook{IsSuper: func(context.Context, uint) (bool, error) { return true, nil }})
	RegisterAdminRoleHook(AdminRoleHook{}) // 后登记不完整：不得覆盖
	h, ok := AdminRoleHookFunc()
	require.True(t, ok, "完整钩子应仍在册")
	got, err := h.IsSuper(context.Background(), 1)
	assert.NoError(t, err)
	assert.True(t, got, "后登记的不完整钩子不得顶掉在册完整钩子")
}

// TestAdminRoleHookLastRegistrationWinsAndReset 管理端默认角色钩子的单值语义：
// 后登记覆盖先登记、复位后回出厂形态（未登记）。
func TestAdminRoleHookLastRegistrationWinsAndReset(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)
	mk := func(v bool) func(context.Context, uint) (bool, error) {
		return func(context.Context, uint) (bool, error) { return v, nil }
	}
	RegisterAdminRoleHook(AdminRoleHook{IsSuper: mk(true)})
	RegisterAdminRoleHook(AdminRoleHook{IsSuper: mk(false)})
	h, ok := AdminRoleHookFunc()
	require.True(t, ok)
	got, err := h.IsSuper(context.Background(), 7)
	assert.NoError(t, err)
	assert.False(t, got, "后登记覆盖先登记")
	ResetForTest()
	_, ok = AdminRoleHookFunc()
	assert.False(t, ok, "复位后回出厂形态")
}

// TestSelfServiceRoutesRegisterAndReset 本人自助路由登记位：method/path 空
// 不入列、三元组重复忽略、按登记序、去重、只取本端口、复位后清空。
func TestSelfServiceRoutesRegisterAndReset(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)
	RegisterSelfServiceRoute(PortAdmin, "", "/x")     // method 空：不入列
	RegisterSelfServiceRoute(PortAdmin, "DELETE", "") // path 空：不入列
	RegisterSelfServiceRoute(PortAdmin, "DELETE", "/admin/account/auth/tokens")
	RegisterSelfServiceRoute(PortAdmin, "DELETE", "/admin/account/auth/tokens") // 重复忽略
	RegisterSelfServiceRoute(PortAdmin, "PUT", "/admin/account/auth/passwords")
	RegisterSelfServiceRoute(PortUser, "PUT", "/user/account/auth/passwords")

	got := SelfServiceRoutes(PortAdmin)
	assert.Equal(t, []SelfServiceRoute{
		{Port: PortAdmin, Method: "DELETE", Path: "/admin/account/auth/tokens"},
		{Port: PortAdmin, Method: "PUT", Path: "/admin/account/auth/passwords"},
	}, got, "按登记序、去重、只取本端口")
	ResetForTest()
	assert.Empty(t, SelfServiceRoutes(PortAdmin), "复位后清空")
}

// TestSelfServiceRoutesReadLockFree 读侧零分配（每请求调用的热路径）：登记后
// 重复读取不分配；旧快照不随后续登记变化。
func TestSelfServiceRoutesReadLockFree(t *testing.T) {
	t.Cleanup(ResetForTest)
	RegisterSelfServiceRoute(PortAdmin, "DELETE", "/admin/account/auth/tokens")
	RegisterSelfServiceRoute(PortAdmin, "PUT", "/admin/account/auth/passwords")

	first := SelfServiceRoutes(PortAdmin)
	allocs := testing.AllocsPerRun(200, func() { _ = SelfServiceRoutes(PortAdmin) })
	assert.Zero(t, allocs, "读侧不得分配")

	RegisterSelfServiceRoute(PortAdmin, "POST", "/admin/account/auth/refresh")
	assert.Len(t, first, 2, "旧快照是登记当时的不可变视图")
	assert.Len(t, SelfServiceRoutes(PortAdmin), 3)
}

// TestSelfServiceRoutesConcurrentRegisterAndRead 并发登记与读取（-race 下无竞争）。
func TestSelfServiceRoutesConcurrentRegisterAndRead(t *testing.T) {
	t.Cleanup(ResetForTest)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func(i int) { defer wg.Done(); RegisterSelfServiceRoute(PortAdmin, "GET", fmt.Sprintf("/p/%d", i)) }(i)
		go func() { defer wg.Done(); _ = SelfServiceRoutes(PortAdmin) }()
	}
	wg.Wait()
	assert.Len(t, SelfServiceRoutes(PortAdmin), 50)
}

// TestRESTFulIgnoresRegisterAndReset RESTFul 内容协商豁免登记位：method/path
// 空不入列、三元组重复忽略、按登记序只取本端口、Reset 后清空。
func TestRESTFulIgnoresRegisterAndReset(t *testing.T) {
	// 注册即挂清理：消除复跑迭代间的跑序耦合（残留注册靠别用例互救）
	t.Cleanup(ResetForTest)
	RegisterRESTFulIgnore(PortAdmin, "", "/x")  // method 空：不入列
	RegisterRESTFulIgnore(PortAdmin, "GET", "") // path 空：不入列
	RegisterRESTFulIgnore(PortAdmin, "GET", "/admin/build/builds/:id/log/stream")
	RegisterRESTFulIgnore(PortAdmin, "GET", "/admin/build/builds/:id/log/stream") // 重复忽略
	RegisterRESTFulIgnore(PortAdmin, "GET", "/admin/audit/domain-audits/export")
	RegisterRESTFulIgnore(PortUser, "GET", "/user/build/builds/:id/log/stream")

	got := RESTFulIgnores(PortAdmin)
	assert.Equal(t, []RESTFulIgnore{
		{Port: PortAdmin, Method: "GET", Path: "/admin/build/builds/:id/log/stream"},
		{Port: PortAdmin, Method: "GET", Path: "/admin/audit/domain-audits/export"},
	}, got, "按登记序、去重、只取本端口")
	assert.Len(t, RESTFulIgnores(PortUser), 1, "按端口隔离")
	ResetForTest()
	assert.Empty(t, RESTFulIgnores(PortAdmin), "复位后清空")
	assert.Empty(t, RESTFulIgnores(PortUser), "复位后清空")
}

// TestRESTFulIgnoresReadLockFree 读侧零分配（每请求调用的热路径）：登记后
// 重复读取不分配；旧快照不随后续登记变化。
func TestRESTFulIgnoresReadLockFree(t *testing.T) {
	t.Cleanup(ResetForTest)
	RegisterRESTFulIgnore(PortAdmin, "GET", "/admin/x/y")
	RegisterRESTFulIgnore(PortAdmin, "GET", "/admin/build/builds/:id/log/stream")

	first := RESTFulIgnores(PortAdmin)
	allocs := testing.AllocsPerRun(200, func() { _ = RESTFulIgnores(PortAdmin) })
	assert.Zero(t, allocs, "读侧不得分配")

	RegisterRESTFulIgnore(PortAdmin, "GET", "/admin/x/z")
	assert.Len(t, first, 2, "旧快照是登记当时的不可变视图")
	assert.Len(t, RESTFulIgnores(PortAdmin), 3)
}

// TestRESTFulIgnoresConcurrentRegisterAndRead 并发登记与读取（-race 下无竞争）。
func TestRESTFulIgnoresConcurrentRegisterAndRead(t *testing.T) {
	t.Cleanup(ResetForTest)
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(2)
		go func(i int) { defer wg.Done(); RegisterRESTFulIgnore(PortAdmin, "GET", fmt.Sprintf("/admin/x/%d", i)) }(i)
		go func() { defer wg.Done(); _ = RESTFulIgnores(PortAdmin) }()
	}
	wg.Wait()
	assert.Len(t, RESTFulIgnores(PortAdmin), 50)
}

// TestRegisterMigrationVersioned 具名版本化迁移登记位：空名/缺 Up 报错不
// 登记、重名报 ErrDuplicateMigration 哨兵（errors.Is 可判）、返回副本改动
// 不回写注册表。
func TestRegisterMigrationVersioned(t *testing.T) {
	t.Cleanup(ResetForTest)
	up := func(context.Context, *gorm.DB) error { return nil }

	require.NoError(t, RegisterMigrationVersioned(Migration{Name: "0001_a_baseline", Up: up, Checksum: "0.5.6"}))
	require.Error(t, RegisterMigrationVersioned(Migration{Name: "", Up: up}), "空名应报错")
	require.Error(t, RegisterMigrationVersioned(Migration{Name: "0002_a_x"}), "缺 Up 应报错")
	err := RegisterMigrationVersioned(Migration{Name: "0001_a_baseline", Up: up})
	require.True(t, errors.Is(err, ErrDuplicateMigration), "重名应为 ErrDuplicateMigration: %v", err)

	got := MigrationsVersioned()
	require.Len(t, got, 1, "报错项不登记")
	require.Equal(t, "0001_a_baseline", got[0].Name)
	require.Equal(t, "0.5.6", got[0].Checksum)
	got[0].Name = "mutated"
	require.Equal(t, "0001_a_baseline", MigrationsVersioned()[0].Name, "返回副本")
}

// TestResetForTestClearsVersionedMigrations 复位连带清具名迁移登记表
// （复跑 -count=2 不累积）。
func TestResetForTestClearsVersionedMigrations(t *testing.T) {
	require.NoError(t, RegisterMigrationVersioned(Migration{Name: "0001_a_baseline", Up: func(context.Context, *gorm.DB) error { return nil }}))
	ResetForTest()
	require.Empty(t, MigrationsVersioned())
}

// TestMigrationsReturnsCopy Migrations 返回副本：外部改动不得波及登记表
// （与 MigrationsVersioned 同一口径）。
func TestMigrationsReturnsCopy(t *testing.T) {
	t.Cleanup(ResetForTest)
	RegisterMigration(func(context.Context) error { return nil })
	got := Migrations()
	require.Len(t, got, 1)
	got[0] = nil
	rest := Migrations()
	require.NotNil(t, rest[0], "登记表不应被外部改动波及")
}
