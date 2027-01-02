---
paths:
  - "/modules/*/internal/core/**"
  - "/modules/*/module.go"
---

# 定时任务与命令约定

## Handler 组织

在模块内实现任务函数，经模块 `Register()` 方法（`modules/<模块>/module.go`，
由 `modules/modules.go` 清单循环调用）登记进 registry——**不存在全局注册文件**。

快速路径：`mooth add-job <模块> --name <模块.动作> --spec "<cron>"` /
`mooth add-cmd <模块> --name <模块:动作>`——生成 `internal/core/<name_snake>.go`
任务/命令体函数（Run<Pascal> 骨架）与 Register 登记（插对应前插锚之前），
幂等语义与全量用法见 `.claude/skills/mooth/`：

```go
// modules/example/module.go
func (m *module) Register() {
    // 定时任务示例：每 10 分钟执行（业务入口在 internal/core）
    registry.RegisterJob(registry.Job{
        Name: "example.simple",
        Spec: "*/10 * * * *",
        Run:  core.RunExample,
    })

    // 一次性命令示例：-mode=cmd -cmd.name=example-simple -cmd.args=ver:v1
    registry.RegisterCommand(registry.Command{
        Name: "example-simple",
        Run: func(ctx context.Context, args map[string]string) error { ... },
    })

    // NOTE: 新任务登记加在此处之前
    // NOTE: 新命令登记加在此处之前
}
```

## 开发约定

- 必须实现 `job.ICommandJob` 接口
  - 方法签名：`Run(args ...string) error`
- 定时任务/命令在**模块 `Register()` 方法** 中经 `registry.RegisterJob/RegisterCommand` 登记，新代码插前插锚之前（前插锚恒在登记区末尾；标记形态与空行约定见 coding-standard「注释约定」）。
- **防重入默认由 crontab 运行器外层装饰器承担**（跨实例=分布式锁，同进程=任务名级互斥），任务体无需自理：
  - 锁键：`jobTask:{任务名}`（registry 任务名原样，如 `jobTask:example.simple`）
  - 上一轮未结束或拿不到锁=本轮跳过（本进程上一轮仍在跑，或另一实例在执行该任务）
  - Redis/locker 未启用=无锁照跑 + crontab 启动时告警一条（多实例部署需启用 locker）
  - 仅**特殊键语义**（跨任务互斥、与命令共键等——先例 `lang:reload` 用 `jobTask:lang:reload`）才在任务体内自理 `global.Locker()` 加锁：键 `jobTask:{业务域}:{动作}`、获取失败 `return nil`（跳过）而非返回错误、`defer` 释放
- 锁 TTL 语义（gomooth/locker v0.2.0 redislock；`global.Locker()` 默认无选项装配）：**有 TTL，默认 30s**（`redislock` `defaultTimeout`），且看门狗默认开启、每 10s（timeout/3）自动续期——持有者存活期间锁不过期（超长任务安全，进程在续期就在）；持有者崩溃后锁最长 30s 自然释放（`Close()` 不主动清锁、依赖 TTL 过期），无需人工清理崩溃残留锁
- 任务体使用传入的 ctx（单轮超时经 ctx 取消传达）；不要在任务内部另建 `context.Background()`（超时对它无效）

## 命令约定

- 命名规则：`:` 分隔业务域和动作（`lang:reload`），简单命令 `-` 分隔（`example-simple`）。
- 命令参数以 `map[string]string` 传入（`-cmd.args=key:value` 由 bootstrap 统一解析）；需要别名时在 Run 内自行取 `args["ver"]`/`args["version"]`。
