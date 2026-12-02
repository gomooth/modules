---
paths:
  - "/shared/ecode/**"
  - "/shared/lang/**"
  - "/modules/*/internal/ecode/**"
  - "/modules/*/langs/**"
---

# 错误码与词条规则

## 错误码编号规则

错误码按位数分层（**位数即命名空间**，只约定 4-6 位）：4 位 = shared 语义码、5 位 = 自建模块码、6 位 = 市场模块码。位数分区使自建与市场模块**结构性不撞码**（自建永远 5 位、市场永远 6 位）。模序=码/1000 恒成立（5 位模序 10-99；6 位前 3 位模序 100-999，市场模块序号从 101 起分配）。新增错误码在对应文件按分类插 `// NOTE:` 锚上方递增：

| 范围 | 定义位置 | 用途 |
|------|---------|------|
| `3xxx` | `shared/ecode/error_code.go` | 请求/数据错误（通用语义） |
| `4xxx` | `shared/ecode/error_code.go` | 认证/授权错误（通用语义） |
| `10001–99999` | `modules/<模块>/internal/ecode` | 自建模块码（5 位，模序号 10-99×1000，mooth 自动分配；段声明见模块 README `ecode: Nxxxx`） |
| `101000–999999` | 市场仓模块 `internal/ecode` | 市场模块码（6 位，前 3 位模序 100-999，序号 101 起分配；每模块 999 码） |

## 语言包与国际化

翻译文件按语言标识（如 `zh-CN`、`en-US`）分放两处：通用码词条在 `shared/lang/langs/`，模块码词条在 `modules/<模块>/langs/`；错误 KEY 保持 **code 数值升序**（如 3001 → 3010 → 4000 → 11001，archtest 守护断言）；支持的语言标识以这两处实际文件为准。

原 6 位占位消息码（100xxx）已随错误码位数分区退役（6 位区划归市场模块），当前零消费、不预留位数；业务消息码出现时另行约定（`shared/lang/msg.go` 留有声明锚）。启用方式：

- 面内响应统一：`lang.NewResponse(ctx, true)`（`shared/lang` 共享权威，i18n 错误翻译）；account 模块内等价薄壳 `helper.NewResponse(ctx, true)`（模块私有，跨模块勿 import）
