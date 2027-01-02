// Package registry 是模块装配中心：各模块经装配清单把面/任务/命令/
// 消费者登记进来，端口运行器与 crontab/command/queuer 按端口与类别取出挂载。
// 平台层 internal/* 不 import 任何模块；唯一中心（modules 清单）由 mooth 生成维护。
package registry

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/mq"
	"gorm.io/gorm"
)

// Port 端口名：一张受众面一个端口，各端口鉴权独立。
type Port string

const (
	PortUser    Port = "user"    // 用户端（:8000）
	PortAdmin   Port = "admin"   // 管理端（:8001）
	PortOpenAPI Port = "openapi" // 三方开放面
)

// Scope 形态作用域启动钩子的作用域名（RegisterBootHookScoped / BootHooksScoped），
// 取值即运行形态名：同一镜像分进程部署时，只属于某一形态的启动职责按此归组。
const (
	ScopeUser     = "user"     // 用户端进程
	ScopeAdmin    = "admin"    // 管理端进程
	ScopeOpenAPI  = "openapi"  // 三方开放面进程
	ScopeCronjob  = "cronjob"  // 定时任务进程
	ScopeConsumer = "consumer" // 消息消费进程
)

// Mode 运行形态名（-mode 取值）。单形态与其作用域同名；其余为组合形态与别名：
// all = 全部运行器；worker = 定时任务 + 消息消费；cmd / command = 一次性命令；
// cron / job = cronjob 的别名。形态 → 运行器的装配在 cmd/server/main.go，形态 →
// 钩子作用域的映射在 internal/bootstrap/mode.go，两处都引用这组常量。
const (
	ModeAll      = "all"
	ModeUser     = ScopeUser
	ModeAdmin    = ScopeAdmin
	ModeOpenAPI  = ScopeOpenAPI
	ModeCronjob  = ScopeCronjob
	ModeCron     = "cron"
	ModeJob      = "job"
	ModeConsumer = ScopeConsumer
	ModeWorker   = "worker"
	ModeCmd      = "cmd"
	ModeCommand  = "command"
)

var (
	mu                  sync.Mutex
	routeSet            = make(map[Port][]func(*gin.Engine))
	portMiddlewareSet   = make(map[Port][]portMiddlewareEntry)
	jobList             []Job
	commands            = make(map[string]Command)
	mqList              []Consumer
	bootHooks           []func(ctx context.Context) error
	scopedBootHooks     []scopedBootHookEntry
	migrations          []func(ctx context.Context) error
	migrationsVersioned []Migration

	// adminRoleCheckFactories 管理端守卫角色段注入位（追加；未登记=出厂默认）。
	adminRoleCheckFactories []func() gin.HandlerFunc
	// adminLoginGates 管理端登录资格闸注入位（追加；未登记=出厂默认）。
	adminLoginGates []func(ctx context.Context, userID uint) bool
	// adminRoleHook 管理端默认角色钩子注入位（单值，后注册覆盖）。
	adminRoleHook *AdminRoleHook
	// selfServiceRoutes 本人自助路由登记表（追加去重；授权模块据此放行）。
	selfServiceRoutes []SelfServiceRoute
	// selfServiceView 登记表的无锁读视图：登记 / 复位时在锁内重建，读侧原子加载零分配。
	selfServiceView atomic.Pointer[map[Port][]SelfServiceRoute]
	// restfulIgnores RESTFul 内容协商豁免登记表（追加去重；守卫链请求期读取放行）。
	restfulIgnores []RESTFulIgnore
	// restfulIgnoreView 登记表的无锁读视图：登记 / 复位时在锁内重建，读侧原子加载零分配。
	restfulIgnoreView atomic.Pointer[map[Port][]RESTFulIgnore]
)

// ResetForTest 清空全部注册表（测试专用：进程内复跑重置——
// `go test -count=2` 第二迭代注册累积会炸数量断言；生产代码禁止调用。
// 全清所有表：依赖跨用例注册共享或包 init 注册的场景勿在包中段调用）。
func ResetForTest() {
	mu.Lock()
	defer mu.Unlock()
	routeSet = make(map[Port][]func(*gin.Engine))
	portMiddlewareSet = make(map[Port][]portMiddlewareEntry)
	jobList = nil
	commands = make(map[string]Command)
	mqList = nil
	bootHooks = nil
	scopedBootHooks = nil
	migrations = nil
	migrationsVersioned = nil
	adminRoleCheckFactories = nil
	adminLoginGates = nil
	adminRoleHook = nil
	selfServiceRoutes = nil
	selfServiceView.Store(nil)
	restfulIgnores = nil
	restfulIgnoreView.Store(nil)
}

// RegisterAdminRoleCheck 登记管理端守卫的角色校验段实现（模块 Register 相位
// 注入，如 RBAC 的权限校验件；多次登记按序追加，调用方逐个挂载、任一拒绝
// 即止）。未登记时调用方（account 守卫组合单点）用出厂默认（WithRole 枚举
// 校验）；登记非空时出厂默认不叠加——登记即接管、卸载自动回退的段反转契约位。
func RegisterAdminRoleCheck(factory func() gin.HandlerFunc) {
	if factory == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	adminRoleCheckFactories = append(adminRoleCheckFactories, factory)
}

// AdminRoleChecks 取管理端守卫角色段工厂（注册顺序；返回切片副本，改动
// 不回写注册表）。长度为 0 表示未登记，调用方走出厂默认。
func AdminRoleChecks() []func() gin.HandlerFunc {
	mu.Lock()
	defer mu.Unlock()
	factories := make([]func() gin.HandlerFunc, len(adminRoleCheckFactories))
	copy(factories, adminRoleCheckFactories)
	return factories
}

// RegisterAdminLoginGate 登记管理端登录资格闸（模块 Register 相位注入；
// 多次登记按序追加、须全部通过，登记非空时出厂默认不叠加）。返回值契约：
// true=准许签发 admin JWT、false=拒绝。
// 实现方必须 fail-secure：查库失败按 false 折叠、不得 panic、不得慢查询
// 拖垮登录链路（gate 挂在登录同步路径上）。
func RegisterAdminLoginGate(fn func(ctx context.Context, userID uint) bool) {
	if fn == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	adminLoginGates = append(adminLoginGates, fn)
}

// AdminLoginGates 取管理端登录资格闸（注册顺序；返回切片副本，改动不
// 回写注册表）。长度为 0 表示未登记，调用方走出厂默认（genre 超管判定）。
func AdminLoginGates() []func(ctx context.Context, userID uint) bool {
	mu.Lock()
	defer mu.Unlock()
	gates := make([]func(ctx context.Context, userID uint) bool, len(adminLoginGates))
	copy(gates, adminLoginGates)
	return gates
}

// AdminRoleHook 管理端默认角色钩子：角色模块 Register 相位注入，account 的
// 自动建号/超管判定链路消费（未登记时调用方走出厂默认——登记即接管、卸载
// 自动回退）。IsSuper 必填，其余三函数可选（nil 表示无该能力）；实现方查库
// 失败返回 error、不得 panic、不得慢查询拖垮登录链路。
type AdminRoleHook struct {
	// IsSuper 判定用户是否超管（必填，缺失的钩子不予登记）。
	IsSuper func(ctx context.Context, userID uint) (bool, error)
	// CheckDefaultRole 判定角色是否默认角色（可选）。
	CheckDefaultRole func(ctx context.Context, roleID uint) (bool, error)
	// BindRole 为用户绑定角色（可选）。
	BindRole func(ctx context.Context, userID, roleID uint) error
	// FallbackDefaultRoleID 取兜底默认角色 ID（可选）。
	FallbackDefaultRoleID func(ctx context.Context) (uint, error)
}

// RegisterAdminRoleHook 登记管理端默认角色钩子（单值注入位：与追加型注入位
// 不同，后登记覆盖先登记，只认最后一份完整实现）。IsSuper 缺失视为不完整
// 实现，不登记并告警。
func RegisterAdminRoleHook(h AdminRoleHook) {
	if h.IsSuper == nil {
		slog.Warn("admin role hook missing IsSuper, skip registration")
		return
	}
	mu.Lock()
	defer mu.Unlock()
	adminRoleHook = &h
}

// AdminRoleHookFunc 取管理端默认角色钩子（未登记返回 false，调用方走出厂
// 默认）。返回结构为副本，改动不回写注册表。
func AdminRoleHookFunc() (AdminRoleHook, bool) {
	mu.Lock()
	defer mu.Unlock()
	if adminRoleHook == nil {
		return AdminRoleHook{}, false
	}
	return *adminRoleHook, true
}

// SelfServiceRoute 本人自助路由登记项：Port 为所属端口，Method+Path 是
// 精确放行键（Path 为含前缀的完整路由模板）。
type SelfServiceRoute struct {
	Port   Port
	Method string
	Path   string
}

// RegisterSelfServiceRoute 登记已登录用户的本人自助路由（登出、改密等；
// 挂载期注入，与路由定义同处求值）。用途：授权模块的权限校验件对已登录用户的
// 本人自助路由按 method + 路由模板精确放行——这些请求不落角色权限判定。
// 登记方用与路由注册处同一表达式拼前缀（facepath.Prefix，兼容目录/域名
// 两种端口隔离）。method 或 path 为空不入列；同一三元组重复登记忽略。
// 消费方契约：读取侧须在请求期调用 SelfServiceRoutes 取放行表，不得在守卫
// 构造期快照——登记可能晚于守卫构造（宿主模块挂载序不定）。
func RegisterSelfServiceRoute(port Port, method, fullPath string) {
	if method == "" || fullPath == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	r := SelfServiceRoute{Port: port, Method: method, Path: fullPath}
	for _, got := range selfServiceRoutes {
		if got == r {
			return
		}
	}
	selfServiceRoutes = append(selfServiceRoutes, r)
	rebuildSelfServiceView()
}

// rebuildSelfServiceView 按 selfServiceRoutes 重建无锁读视图（每端口独立
// 切片、保持登记序）。调用方须已持 mu。
func rebuildSelfServiceView() {
	m := make(map[Port][]SelfServiceRoute, 3)
	for _, r := range selfServiceRoutes {
		m[r.Port] = append(m[r.Port], r)
	}
	selfServiceView.Store(&m)
}

// SelfServiceRoutes 取某端口的本人自助路由：返回登记表的不可变快照（调用方
// 不得改写）；未登记返回 nil。须在请求期调用、不得在守卫构造期快照——登记
// 可能晚于守卫构造（宿主模块挂载序不定）。
func SelfServiceRoutes(port Port) []SelfServiceRoute {
	if v := selfServiceView.Load(); v != nil {
		return (*v)[port]
	}
	return nil
}

// RegisterBootHook 登记启动钩子：在基础设施初始化与迁移完成后执行
// （模块自治的启动职责，如 account 的管理员种子）。
func RegisterBootHook(fn func(ctx context.Context) error) {
	if fn == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	bootHooks = append(bootHooks, fn)
}

// BootHooks 取全部启动钩子（注册顺序）。
func BootHooks() []func(ctx context.Context) error {
	mu.Lock()
	defer mu.Unlock()
	return bootHooks
}

// scopedBootHookEntry 形态作用域启动钩子登记项：scope=运行形态名，fn=钩子。
type scopedBootHookEntry struct {
	scope string
	fn    func(ctx context.Context) error
}

// RegisterBootHookScoped 登记形态作用域启动钩子：执行时机同 RegisterBootHook
// （基础设施初始化与迁移完成后），但只在作用域属于本进程运行形态时才跑。
// scope 取形态作用域名（ScopeUser / ScopeAdmin / ScopeOpenAPI / ScopeCronjob /
// ScopeConsumer），本进程的作用域集合由 bootstrap 按 -mode 映射（modeScopes）。
// 用途：同一镜像分进程部署时，只属于某一形态的启动职责（如常驻同步器只随
// api 进程）不得在别的进程（如 worker）里启动；全形态都要跑的启动职责仍用
// RegisterBootHook。scope 不是形态名（如 all、worker、cmd）的钩子没有任何进程
// 会执行——登记处不校验，调用方按形态名登记。同 scope 多钩子按注册顺序执行；
// nil 钩子或空 scope 直接返回（不入列）。
func RegisterBootHookScoped(scope string, fn func(ctx context.Context) error) {
	if fn == nil || scope == "" {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	scopedBootHooks = append(scopedBootHooks, scopedBootHookEntry{scope: scope, fn: fn})
}

// BootHooksScoped 取某作用域的全部启动钩子（注册顺序；未登记的 scope 返回
// 空）。返回切片为副本，调用方改动不回写注册表。
func BootHooksScoped(scope string) []func(ctx context.Context) error {
	mu.Lock()
	defer mu.Unlock()
	var out []func(ctx context.Context) error
	for _, h := range scopedBootHooks {
		if h.scope == scope {
			out = append(out, h.fn)
		}
	}
	return out
}

// RegisterMigration 登记迁移钩子：表的所有者（模块或平台 store）声明自己的
// AutoMigrate，经 MigrateData 统一执行（auto_migrate 配置门控， // 迁移所有权分布式——消除迁移侧与模块侧的双份模型定义）。
func RegisterMigration(fn func(ctx context.Context) error) {
	if fn == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	migrations = append(migrations, fn)
}

// Migrations 取全部迁移钩子（注册顺序）。
func Migrations() []func(ctx context.Context) error {
	mu.Lock()
	defer mu.Unlock()
	out := make([]func(ctx context.Context) error, len(migrations))
	copy(out, migrations)
	return out
}

// Migration 具名版本化迁移登记项：Name 全局唯一（惯例「序号_所有者_说明」，
// 如 0001_account_baseline），Up 由迁移执行器在该迁移的目标连接上调用：
// 目标连接与应用记录表同库且方言 DDL 事务化（postgres/sqlite）时二者同事务
// 成败；跨库或 MySQL（DDL 隐式提交）时不能同事务（见 Migrator.Run）。
type Migration struct {
	Name string
	Up   func(ctx context.Context, db *gorm.DB) error
	// DBConnect 返回迁移执行所在的连接名（[data.persistent.connects] 的
	// name）；nil = platform。迁移登记先于配置解析——装配期只登记函数、
	// 不在登记期求值（此时求值恒得 platform），由 MigrateData 在执行期调用，
	// 返回值原样作连接名（空串不折算为 platform，取不到连接即报错）。
	// 应用记录表 schema_migrations 恒在 platform 上，不受此影响。
	DBConnect func() string
	// Checksum 可选；约定填引入它的模板版本号；内容变必须改——账本已记录
	// 非空 checksum 且与代码不等时执行器报 `ErrMigrationChecksumMismatch`。
	Checksum string
}

// ErrDuplicateMigration 具名迁移重名登记——哨兵供 errors.Is 精确判定。
var ErrDuplicateMigration = errors.New("versioned migration duplicate registration")

// RegisterMigrationVersioned 登记具名版本化迁移：forward-only，仅在
// schema_migrations 无该名记录时执行一次（产品化升级的基座）。迁移名是
// 应用记录的主键——重名即两个所有者抢同一条记录，与空名、缺 Up 一并
// 返回错误且不登记。与 RegisterMigration（每次启动都跑的幂等基线闭包）
// 并列共存，互不影响。
func RegisterMigrationVersioned(m Migration) error {
	if m.Name == "" {
		return errors.New("versioned migration name is empty")
	}
	if m.Up == nil {
		return fmt.Errorf("versioned migration %q up is nil", m.Name)
	}
	mu.Lock()
	defer mu.Unlock()
	for _, registered := range migrationsVersioned {
		if registered.Name == m.Name {
			return fmt.Errorf("%s: %w", m.Name, ErrDuplicateMigration)
		}
	}
	migrationsVersioned = append(migrationsVersioned, m)
	return nil
}

// MigrationsVersioned 取全部具名版本化迁移（登记顺序即执行顺序；返回
// 副本，改动不回写注册表）。
func MigrationsVersioned() []Migration {
	mu.Lock()
	defer mu.Unlock()
	out := make([]Migration, len(migrationsVersioned))
	copy(out, migrationsVersioned)
	return out
}

// RegisterRoutes 登记某端口的一组路由挂载函数（可多模块追加，按注册顺序挂载）。
func RegisterRoutes(port Port, mount func(*gin.Engine)) {
	if mount == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	routeSet[port] = append(routeSet[port], mount)
}

// Routes 取某端口的全部挂载函数（注册顺序）。
func Routes(port Port) []func(*gin.Engine) {
	mu.Lock()
	defer mu.Unlock()
	return routeSet[port]
}

// 面级中间件顺序权重：数值小者先挂载（gin Use 先者外层——包住后续件）。
// OrderCapture 采集/遥测层（审计类：恒挂、覆盖一切含缓存命中请求，必须
// 在功能件外侧）；OrderFeature 功能层（HTTPCache 类）。同权重保持注册序。
// 采集件挂 OrderCapture——缓存命中请求也落审计行（请求级采集语义）。
const (
	OrderCapture = 0
	OrderFeature = 100
)

// portMiddlewareEntry 面级件登记项：工厂 + 顺序权重（注册序即切片序）。
type portMiddlewareEntry struct {
	order   int
	factory func() []gin.HandlerFunc
}

// RegisterPortMiddleware 登记某端口的面级中间件工厂（可多模块追加，按
// （order, 注册序）挂载；factory 在端口装配期调用——返回 nil 表示该件
// 禁用不挂载）。
// 面级件随端口 setup closure 装配、先于一切面路由注册：
// gin Use 只对后续路由生效，面挂载序=modules.go 清单序不可依赖——
// 实现带模块依赖时这是模块→平台的唯一通道，RegisterRoutes 同族。
func RegisterPortMiddleware(port Port, order int, factory func() []gin.HandlerFunc) {
	if factory == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	portMiddlewareSet[port] = append(portMiddlewareSet[port], portMiddlewareEntry{order: order, factory: factory})
}

// PortMiddlewares 取某端口的面级中间件工厂（（order, 注册序）稳定排序）。
func PortMiddlewares(port Port) []func() []gin.HandlerFunc {
	mu.Lock()
	defer mu.Unlock()
	entries := make([]portMiddlewareEntry, len(portMiddlewareSet[port]))
	copy(entries, portMiddlewareSet[port])
	sort.SliceStable(entries, func(i, j int) bool {
		return entries[i].order < entries[j].order
	})
	out := make([]func() []gin.HandlerFunc, len(entries))
	for i, e := range entries {
		out[i] = e.factory
	}
	return out
}

// Job 定时任务登记项：Name 用于失败落库与日志，Spec 为 cron 表达式。
type Job struct {
	Name string
	Spec string
	// Timeout 单轮执行超时（可选，>0 时优先于 [job].timeout；任务体须使用传入的 ctx 才受超时约束）。
	Timeout time.Duration
	Run     func(ctx context.Context) error
}

// RegisterJob 登记定时任务（crontab 运行器统一包装日志/失败落库）。
func RegisterJob(j Job) {
	mu.Lock()
	defer mu.Unlock()
	jobList = append(jobList, j)
}

// Jobs 取全部定时任务。
func Jobs() []Job {
	mu.Lock()
	defer mu.Unlock()
	return jobList
}

// Command 一次性命令登记项：args 为 key:value 解析后的参数表。
type Command struct {
	Name string
	Run  func(ctx context.Context, args map[string]string) error
}

// RegisterCommand 登记一次性命令；重名 warn 跳过（沿用现状语义）。
func RegisterCommand(c Command) {
	mu.Lock()
	defer mu.Unlock()
	if _, ok := commands[c.Name]; ok {
		slog.Warn("command duplicate registration, skip", "name", c.Name)
		return
	}
	commands[c.Name] = c
}

// CommandByName 按名取一次性命令。
func CommandByName(name string) (Command, bool) {
	mu.Lock()
	defer mu.Unlock()
	c, ok := commands[name]
	return c, ok
}

// Consumer 消费者登记项：Engine ∈ {redis, kafka, httpsqs, rabbitmq}。
// 处理器二选一：Handle 为归一化消息处理签名（引擎适配由 queuer 运行器完成）；
// Handler 为原生 mq.IHandler——运行器把引擎给的原始消息原样交给它（引擎
// 身份与专有字段保留），它若另实现 mq.DeadLetterHandler 即承载业务死信
// （重试耗尽后先于平台落库被调用）。两者同时登记或都留空，运行器启动报错。
type Consumer struct {
	Engine  string
	Topic   string
	Group   string
	Handle  func(ctx context.Context, topic string, payload []byte) error
	Handler mq.IHandler
}

// RegisterConsumer 登记消费者。
func RegisterConsumer(c Consumer) {
	mu.Lock()
	defer mu.Unlock()
	mqList = append(mqList, c)
}

// Consumers 取全部消费者。
func Consumers() []Consumer {
	mu.Lock()
	defer mu.Unlock()
	return mqList
}
