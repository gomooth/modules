# rbac 模块

ecode: 101xxx

Rbac 领域模块（mooth new-module 生成， 模块解剖）。

## 面
- adminapi（管理端，薄：controller 与路由挂载）

## 配置（[modules.rbac]）

| 键 | 缺省 | 说明 |
| --- | --- | --- |
| `db_connect` | `platform` | 模块使用的数据库连接名 |
| `heal_super_role` | `true` | super 角色启动纠正开关（见下节） |
| `super_user_id` | `1` | super 入口账号（须在账号模块持有 super 角色才参与绑定） |

## super 保留角色

角色标题 `super` 为保留名：接口层拒绝删除/停用/改标题/新建同名（改备注
照常）；用户换绑后系统必须仍有至少一个有效 super 持有人。多个管理员同时
换绑时，守卫以各自请求时点的持有人情况判定，高频并发场景建议串行操作。

启动时自动保障 super 可用：super 行被软删则复活、被停用则纠正回启用态、
入口账号绑定缺失则重建（先在账号模块确认该账号持有 super 角色）。发生过
纠正即失效权限缓存。`heal_super_role = false` 时只检查告警不修复；super
完全不存在时新建并绑定不受该开关控制（首次启动必须能出 super）。

临时停用 super 只能在数据库里直接做（`UPDATE roles SET state = 0 WHERE
title = 'super'`）；开关打开时，下次启动会被纠正回启用状态。

## 登录闸

安装 rbac 后，管理端登录由「持任一启用角色即可登录」把关；登录后无权限
的接口返回 403。super 角色被停用期间，仅持 super 的账号过不了登录闸；开
关打开时下次启动自动纠正回启用态（见上节），纠正后该账号恢复登录资格。

变更记录见 [CHANGELOG.md](./CHANGELOG.md)。

## 解剖

- `internal/core` 领域引擎（被所有面与 facade 共用）
- `internal/service/<face>` 面的适配服务（能力包，互不依赖）
- `internal/{model,dao,cache,attr,filter}` 数据与查询资产（模块私有）
- `internal/ecode` 模块私有错误码（号段 101xxx）
- `langs/` 模块 i18n 文案
- `facade.go` 跨模块只读契约（唯一对外出口）
