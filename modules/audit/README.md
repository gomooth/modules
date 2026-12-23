# audit 模块

ecode: 12xxx

Audit 领域模块（mooth new-module 生成， 模块解剖）。

## 面
- adminapi（管理端，薄：controller 与路由挂载）
  - domainaudit（领域审计检索/筛选项/导出，薄：controller 与路由挂载）

## 领域审计读侧（adminapi/domainaudit）

- `GET /admin/audit/domain-audits` 分页检索（object_type/object_id/action_type/actor_id 精确过滤，account 模糊按字面匹配，start/end 时间区间）
- `GET /admin/audit/domain-audits/facets` 筛选项词表（对象类型与动作类型的取值集合）
- `GET /admin/audit/domain-audits/export` 流式导出（`format=csv|json`，缺省 csv；单次上限 10000 行、超限拒绝）——浏览器直连下载端点，内容协商豁免经 `registry.RegisterRESTFulIgnore` 在面壳挂载相位登记（与路由注册同一前缀求值）

## 解剖

- `internal/core` 领域引擎（被所有面与 facade 共用）
- `internal/service/<face>` 面的适配服务（能力包，互不依赖）
- `internal/{model,dao,cache,attr,filter}` 数据与查询资产（模块私有）
- `internal/ecode` 模块私有错误码（号段 12xxx）
- `langs/` 模块 i18n 文案
- `facade.go` 跨模块只读契约（唯一对外出口）
