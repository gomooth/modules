ecode: 13xxx

# system 模块

系统域模块：开放面与系统管理面的系统能力族（服务器时间、版本信息等）。

## 谱系与判据

- **无表纯查询域**：无 model/dao/cache/migrate（无表）、无 ecode/langs（无码零词条）；
  号段 `ecode: 13xxx` 声明仅占段（mooth 号段扫描要求全模块声明，archtest 对无
  internal/ecode 目录的模块自动豁免）
- **立域判据**：会长出业务/实体的开放能力立域（audit、system 两例——平台能力长成域）；
  纯机制横切（探活谱系）归 shared（判据全文见 docs/architecture.md「分包与聚合判据」）
- **面**：`openapi/`（三方开放面，AppID+签名鉴权）、`adminapi/`（管理端，JWT+RoleSuper）
- **跨模块消费**：无 facade 出口（无跨模块只读需求；出现时按契约再立）

## 生长路径

新增系统级接口经 mooth 脚手架：`mooth gen-api system <域> --face openapi|admin`。
错误码/词条联动对无码模块由 mooth 连带创建最小骨架（锚+域码+三语言词条，
号段落本模块声明段 13xxx）。
