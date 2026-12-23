# account 用户·角色·权限模块

ecode: 11xxx

模板自带模块（登录/用户/权限，开箱必备）。ecode 号段 11xxx（模块序号 11）；
OpenAPI 语义码（签名/参数/权限，`internal/ecode/vars.go`）已随位数即类型分层迁入本段。

- 面壳：`userapi/` `adminapi/` `openapi/`（面壳 main.go + 域子包 router+controller；`adminapi/oidc/` = OIDC 统一身份认证登录域，`[modules.account.oidc].enabled` 门控缺省关）
- 能力包：`internal/service/{user,admin,openapi}/<域>`（与 mooth gen-api 嵌套形态一致；`admin/oidc` = 身份源/绑定/回调状态机；`auth/session_admin.go` = 管理面会话差异件单点）
- 模块私有：`internal/{model,dao,cache,attr,filter,ecode,helper,middleware}`；`internal/oidc/` = OIDC 协议客户端纯库包（Discovery/PKCE/换票验签）
- 词条：`langs/{zh-CN,en-US}.json`（11xxx 三十五码，Accept-Language 生效）
- 对外契约：`facade.go`（用户简要信息、角色常量与判断）
