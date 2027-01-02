---
paths:
  - "/modules/**"
  - "/shared/**"
---

# 通用编码约定

跨切面的核心约定，适用于应用层、repository、domain。各路径作用域的具体规则见同目录其他文件。

## 工厂函数模式

`NewXxx()` 工厂函数**不接受** `ctx` 参数，上下文通过各方法参数传递。接口公开、实现私有，工厂返回接口类型（`func NewUser() IUser`）。

## 全局组件

配置、日志、数据库、Redis、分布式锁、缓存等全局组件的访问方式和禁用行为见 `docs/architecture.md`「全局组件访问」。所有组件（Redis/Locker/Cache）未启用时访问返回错误，使用前务必检查。

## 错误码与词条

位数分区（4 位 shared / 5 位自建 / 6 位市场）、NOTE 锚递增与词条规范（键序、`lang.NewResponse`）见 [ecode-lang-standard.md](ecode-lang-standard.md)——编辑 ecode/langs 路径自动注入；service 侧构造器选择见 service-standard「Service 错误处理」。

## 注释约定

两个大写注释标记各管一事，均独立成段（不附着任何声明）、前后各隔一个空行：

- `// SECTION: <名词短语>` 分组标题，承载版式导航——长文件按主题分段，扫标记即得结构
- `// NOTE:` 锚分两种：**前插锚** `// NOTE: 新 X 加在此处之前` 恒在登记区末尾，新代码插其上方；登记区条目保持字典序且键唯一，新条目按序插入正确位置（锚仍是区段末尾标记）；**后插锚** `// NOTE: X 在此声明/实现/登记/组合` 是骨架占位，代码加其下方。脚手架生成的锚勿改勿删

文档注释（紧贴声明上一行的注释，行尾注释不算）每个导出符号必有：首词与标识符同名，不以标记词开头。revive exported 门禁只守跨包可见 API——`internal/`、`testhelper/`、测试文件已按路径豁免（配置见 `.golangci.yml`）。

## 格式与 import 纪律

- 提交前 `make fmt`（`goimports -local server-api`，gofmt 超集：格式 +
  import 三段归位）。CI gate job 与 pre-commit 本地闸同口径
  `goimports -l -local server-api`，段内混排（std/三方/本项目同段）
  即不过闸。
- import 分段恒为三段制：std / 三方 / 本项目（`server-api` 前缀，末段），
  段内按路径字母序，三方合并一段。样例：

```go
import (
	"context"
	"time"

	"gorm.io/gorm"

	"server-api/internal/global"
)
```

## 日志与链路追踪

- 日志必须携带链路 ctx（硬规则见 [log-standard.md](log-standard.md)）；`sample_ratio` 缺省 0.0=全丢弃，`[app.trace]` 手写时必须显式 `sample_ratio = 1.0`。

## 设计模式

- **分层架构**：`Controller → Service → Repository(DAO + Cache) → Database`，依赖单向 — 详见 `docs/architecture.md`
- **私有结构体 + 公开工厂函数**：`type user struct{}` + `func NewUser() IUser`
- **家族优先**：通用能力（缓存、重试、校验、查询构建、分页、错误分类、锁、ID 生成、消息队列等）先取 gomooth 家族包现成件，模块只承载带业务语义的实现；能力索引见 `.claude/skills/family-api/`

## 嵌入字段字面量初始化

结构体字面量初始化含嵌入字段（如 `httpmodel.ResponseModel`）时，直接使用提升字段键（promoted field），不写嵌入类型包装——静态检查（embedded field type can be removed from struct literal）同口径：

```go
// 好：提升字段直写
return &entity{ID: m.ID, Title: m.Title}

// 避免：嵌入类型包装
return &entity{ResponseModel: httpmodel.ResponseModel{ID: m.ID}, Title: m.Title}
```

外层与嵌入字段同名冲突时才显式包装消歧。
