// Package registry 是模块装配中心：各模块经装配清单把面/任务/命令/
// 消费者登记进来，端口运行器与 crontab/command/queuer 按端口与类别取出挂载。
// 平台层 internal/* 不 import 任何模块；唯一中心（modules 清单）由 mooth 生成维护。
package registry

import (
	"context"
	"log/slog"
	"sort"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gomooth/mq"
)

// Port 端口名：一张受众面一个端口，各端口鉴权独立。
type Port string

const (
	PortUser    Port = "user"    // 用户端（:8000）
	PortAdmin   Port = "admin"   // 管理端（:8001）
	PortOpenAPI Port = "openapi" // 三方开放面
)

var (
	mu                sync.Mutex
	routeSet          = make(map[Port][]func(*gin.Engine))
	portMiddlewareSet = make(map[Port][]portMiddlewareEntry)
	jobList           []Job
	commands          = make(map[string]Command)
	mqList            []Consumer
	bootHooks         []func(ctx context.Context) error
	migrations        []func(ctx context.Context) error

	// adminRoleCheckFactories 管理端守卫角色段注入位（追加；未登记=出厂默认）。
	adminRoleCheckFactories []func() gin.HandlerFunc
	// adminLoginGates 管理端登录资格闸注入位（追加；未登记=出厂默认）。
	adminLoginGates []func(ctx context.Context, userID uint) bool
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
	migrations = nil
	adminRoleCheckFactories = nil
	adminLoginGates = nil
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
	return migrations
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
