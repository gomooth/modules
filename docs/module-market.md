# 成品模块安装

模板仓默认只带最小出厂面（登录+超管）。需要完整权限体系（角色/权限点/
菜单/部门/数据权限）时，从市场仓安装 rbac 成品模块——一条命令、装完
即归你所有（源码进你的仓树，可随意修改）。

## 安装三步

```bash
# 1. 安装（在模板仓根目录执行；缺省装该模块的最新发布版）
mooth add-module rbac
#   指定版本：mooth add-module rbac --version 0.2.0（写法 0.2.0/v0.2.0/rbac/v0.2.0 等价）
#   装市场仓主干当前内容：mooth add-module rbac --version HEAD
#   离线/网络不稳：mooth add-module rbac --source /path/to/modules-clone
#   预演不写入：mooth add-module rbac --dry-run（走完取名、特征闸、依赖与幂等校验，输出变更摘要）

# 2. 重启服务（装配新模块；首次启动自动建表+超管种子）

# 3. 同步路由权限点 + 登录配置角色
./main -mode=cmd -cmd.name=rbac:sync-permissions
```

安装器自动完成：模块树落位、`modules.go` 清单接线、`[modules.rbac]`
配置段追加。若模板仓版本过旧（缺少所需能力特征），安装会被**拒绝并给
出升级指引**——不会装出一个编译不过的工程（未守护——mooth 仓域行为）。

装模块后需把 `modules/modules_test.go` 装配计数守护的期望值随实装模块数
对齐（守护注释有指引；跑测试红即提示对数，更新期望值即维护动作）。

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
- 登录闸（装 rbac 后）：持任一启用角色即可登录管理端，登录后无权限的
  接口返回 403（未守护——市场仓域行为）。`super` 为保留角色名：接口层
  拒绝删除/停用/改名/新建同名，停用须在数据库直接操作；rbac 的纠正开关
  打开时，下次启动会自动将其恢复为启用态（详见 modules/rbac/README.md）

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
（mooth 自动分配 11–99 段×1000——扫描各模块 README 的号段声明取下一空段，
市场模块的六位声明自动跳过、不占自建段；10 段为族平台码）——位数即命名空间，天然不冲突（守护测试：`TestEcodeSegmentSynthetic`、`TestModuleEcodeSegmentConsistency`）——位数分区与安装标记绑定对拍。

## 模块版本

市场模块有独立于模板仓的版本：版本是市场仓里它自己的 tag（`rbac/v0.2.0`
形态）。安装与升级缺省取该模块的**最新发布版**，不随市场仓主干漂移；
`--version HEAD` 才取主干当前内容（模块尚无发布版时的唯一取法）。变更
记录随模块安装——`modules/rbac/CHANGELOG.md`，升级 `--dry-run` 预演时会
列出途经各版的变更记录。查看已装模块与有无新版用
`mooth list-modules --installed`（`mooth doctor` 也会提示可升级）。

## 模块升级

```bash
mooth upgrade-module rbac              # 缺省升级到该模块的最新发布版
mooth upgrade-module rbac --version 0.5.0
mooth upgrade-module rbac --version HEAD   # 升到市场仓主干当前内容
mooth upgrade-module rbac --dry-run    # 预演：只看会改什么（含目标版本与途经各版变更记录），不写盘
```

受守护升级（未守护——mooth 仓域行为）：

- **装时基线对拍**：安装时 mooth 落基线（模块根 `.mooth-install.toml`），
  升级先本地判脏——相对基线无本地修改才自动执行（有修改须 `--merge`/
  `--force` 显式表态），任一步失败**恢复升级前状态**（不会留下半装态）
- **破坏性变更拒绝**：新版本删除/改名模型字段、或改变既有字段类型与
  tag（含 gorm 列名变更）时拒绝升级——须 remove+重装+自行迁移数据
- **配置值保留**：`[modules.rbac]` 已设键（如 `strict = false`）回放
  新版；新版未声明的旧键警告列出、不写回
- **数据保全**：升级链不碰数据库文件——表数据天然保留，重启服务即
  AutoMigrate 幂等补列（旧行落零值）

本地修改的出路（工具永不静默动你的代码）：

| 场景 | 出路 |
|---|---|
| 保留修改且升级 | `--merge`：逐文件三方合并——以装时内容为基准，把你的修改合到新版上（基准先在项目 git 历史里按安装基线哈希找，找不到退回市场源已装版本；连续使用 `--merge` 支持）；全程不经 stash、不动 git 暂存区，结果只在工作区 |
| 只要新版 | `--force` 显式放弃（已提交的修改在 git 历史里可 cherry-pick 捞回） |
| 只要自己的 | 不升级——装完即归你 |

`--merge` 有冲突时标记留在文件里、基线照常推进，命令以非零退出码结束（解决冲突后
自行提交）；无法自动合并的文件（如非文本文件）保留本地版并逐个列出。开启了
`core.autocrlf` 的环境里基准可能按字节对拍不上（安装基线哈希取自市场源工作区字节）
——遇到时改用 `--force` 升级后手工重放修改。

升级后三步：重启服务（补列）→ 跑 `rbac:sync-permissions`（新路由入库
权限点）→ 建议提交一次（git 是你的合并底座）。完整契约与旗标见
[mooth 文档](https://github.com/gomooth/mooth/blob/main/docs/upgrade-module.md)。

## 多模块共存

市场模块可以多模块并存安装（`add-module` 逐个执行即可），互不感知——
每模块独立占位三处：`modules/<name>/` 树、`[modules.<name>]` 配置段、
模块清单条目。

### 发现市场目录

```bash
mooth list-modules                 # 人读：名称/版本/号段/出厂标记/描述/依赖面
mooth list-modules --json          # 机器读（AI/脚本消费，字段稳定）
mooth list-modules --source /path/to/modules-clone   # 离线/网络不稳
```

数据源是市场仓的 `.mooth/index.toml` 目录索引，并与 `modules/` 树
双向对拍：树有目录而索引无条目（漏登记）或索引有条目而树无目录
（索引幻觉）都会红（退出码 1）——发现漂移时去市场仓补索引，别绕过。

### 号段分配

市场模块错误码是 6 位（位数即命名空间，完整规则见
`.claude/rules/ecode-lang-standard.md`）：前三位是模块段号，从 **101**
起逐模块递增，每模块占满后三位共 999 个码（如 rbac 为
101000–101999）。第二个市场模块领 102 段（102000–102999），依此类推
——安装不校验号段（模块码是模块内部事实），上架市场前自查不撞段。

### 依赖面声明

每个市场模块的 `modules/<name>/.mooth-module.toml` 声明它对模板仓能力的
依赖（`requires`——「路径:特征串」形态的特征锚）。安装器安装时对拍：
目标模板仓缺特征（通常是模板版本旧于模块要求）即拒绝安装并给出
升级模板指引。模块之间互相依赖的部分走对方的 facade 只读查询（如 rbac
依赖 account 的 facade）——被依赖方若为出厂件（account），则随模板仓
演进，版本由模板平台保证；成品模块互相依赖的版本约束暂未提供，多模块
安装顺序上无要求。

### 安装标记并存

每模块根下有自己的 `.mooth-install.toml` 装时基线（安装器落的版本戳记），
`upgrade-module` 按模块独立判脏与升级——升级 A 模块时兄弟模块 B 的
树、基线、配置段零变化（端到端测试守护此契约）。出厂模块
（account/audit/example/system）随模板仓演进，不适用 remove+add
重装（升级模板仓即获得其演进）。

## 模块退役

```bash
mooth remove-module rbac    # 删模块树+重生成清单+清配置段
```

退役不碰数据库：已建表留存（重装同名模块可续用旧数据）。
守卫/登录闸随模块卸载自动回退出厂形态（超管枚举校验）（未守护——mooth 仓域行为）。
