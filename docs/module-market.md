# 成品模块安装

模板仓默认只带最小出厂面（登录+超管）。需要完整权限体系（角色/权限点/
菜单/部门/数据权限）时，从市场仓安装 rbac 成品模块——一条命令、装完
即归你所有（源码进你的仓树，可随意修改）。

## 安装三步

```bash
# 1. 安装（在模板仓根目录执行；默认拉市场仓最新）
mooth add-module rbac
#   指定版本：mooth add-module rbac --version <tag>（可用 tag 见市场仓 tag 列表）
#   离线/网络不稳：mooth add-module rbac --source /path/to/modules-clone

# 2. 重启服务（装配新模块；首次启动自动建表+超管种子）

# 3. 同步路由权限点 + 登录配置角色
./main -mode=cmd -cmd.name=rbac:sync-permissions
```

安装器自动完成：模块树落位、`modules.go` 清单接线、`[modules.rbac]`
配置段追加。若模板仓版本过旧（缺少所需能力特征），安装会被**拒绝并给
出升级指引**——不会装出一个编译不过的工程（未守护——mooth 仓域行为）。

## 装后须知

### 鉴权请求头是 Authorization: Bearer

受保护路由的 token 经标准凭证头传递（登录 token 在响应 body 的 accessToken 字段；默认为无状态双轨——access 30 分钟短寿命，过期后凭 refreshToken 调 `POST /tokens/refresh` 换新（一次性轮换）；`[app].session_mode = "stateful"` 可切回有状态滑动过期（守护测试：`TestSessionModeFlow`、`TestValidate_SessionMode`））：

```bash
curl -H "Authorization: Bearer <accessToken>" http://127.0.0.1:8001/admin/rbac/profile
```

### 会话形态与升级注意

- **stateless（默认）**：access 30 分钟短寿命 + refresh token 7d（一次性轮换，重放触发族吊销）；登录响应含 accessToken/expire（30 分钟口径）与 refreshToken/refreshExpire（7 天口径）（守护测试：`TestSessionModeFlow`）
- **stateful**（`[app].session_mode` 切换，改后需重启）：滑动过期双窗口——空闲 2h 顺延 + 绝对上限 7d（守护测试：`TestSessionModeFlow`）——双窗口数值（未守护）
- **从 v0.9.x 升级**：缺省形态翻转为 stateless 且无状态 guard 拒有状态 token（守护测试：`TestSessionModeFlow`）——升级部署即全员强制重登（版本域（未守护））；窗口常量在 `modules/account/internal/helper/jwt_option.go`

### 登录需要 redis

管理端/用户端会话为有状态 JWT——**`[data.redis] enabled = true` 后重启**
（默认 example 配置关闭 redis，登录会返回明确错误提示）（守护测试：`TestStatefulStoresRedisDisabled`）。

### strict 缺省拦截（fail-secure）

`[modules.rbac]` 的 `strict`（缺省 true）：未登记进权限点的路由一律
403。装完第一步跑 sync-permissions（把全部管理端路由入库为权限点），
再在管理面把权限点分配给角色。显式放行未登记路由可设 `strict = false`
（放行+告警日志，不建议）（未守护——市场仓域行为）。

### 超管与子管理员

- 内置超管角色 `super`（种子自动创建并绑定 ID=1）：全路由放行、全数据
  可见，管理面 profile 返回 `isSuper: true`（未守护——市场仓域行为）
- 子管理员：管理面建角色→分配权限点/菜单→用户绑定角色（account 侧
  genre 与 RBAC 角色双轨，授权真相在 RBAC）（未守护——市场仓域行为）

### 数据权限（部门维度）

角色可设数据范围（全部/本部门/本部门及下级/自定义部门集）。业务资源
接入为**显式范式**（无全局拦截）：

```go
// service 层解析当前用户可见部门集
sc, err := rbac.Facade.ScopeOf(ctx, userID)
if err != nil { ... }
if !sc.Unrestricted() {
    // dao 层显式拼接部门条件（参照 rbac 自身部门树查询的实现）
}
```

### 错误码段

市场模块错误码为 **6 位**（rbac：101000–101999）。自建模块为 5 位
（mooth 自动分配 10–99 段×1000）——位数即命名空间，天然不冲突（守护测试：`TestEcodeSegmentSynthetic`、`TestModuleEcodeSegmentConsistency`）——位数分区与安装标记绑定对拍。

## 模块退役

```bash
mooth remove-module rbac    # 删模块树+重生成清单+清配置段
```

守卫/登录闸随模块卸载自动回退出厂形态（超管枚举校验）（未守护——mooth 仓域行为）。
