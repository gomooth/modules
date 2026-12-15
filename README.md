# gomooth/modules — 成品模块市场仓

quick-server-template 的成品模块供给仓（完整模板同构 clone 形态）。
使用者经 `mooth add-module <name>` 从本仓抽取模块子树装进自己的模板仓
——装完即归使用者所有（源码落仓树、可随意修改）；升级走受守护的
`mooth upgrade-module`（本地修改永不静默被动）。

## 模块目录

| 模块 | 版本 | 能力 |
|---|---|---|
| rbac | 未发布（首个版本待发布） | 角色/权限点/菜单/部门/数据权限完整体系：管理面 API、权限校验（注入替换出厂守卫角色段）、路由权限点同步命令、超管种子、跨模块只读出口 |

## 版本语义

- **模块版本 = 模块自己的 tag**（`rbac/vX.Y.Z` 附注 tag）——发布走
  `mooth release-module <name> --bump major|minor|patch |
  --version <X.Y.Z>`：归并模块 CHANGELOG.md 的未发布条目为版本节、写
  `.mooth-module.toml` 的 version 声明、打模块 tag；`mooth add-module`
  与 `mooth upgrade-module` 按此取版（缺省装最新发布版）
- 变更记录纪律：每个模块根带自己的 `CHANGELOG.md`（随模块分发）——新
  条目收进「## 未发布」节，发布时由 release-module 转正式版本节；仓根
  `CHANGELOG.md` 是**模板仓镜像**（随基线同步覆盖），与模块各自的
  CHANGELOG.md 互不相干
- 旧整仓 tag（`v0.7.2`、`v0.8.0`）已退役、保留作历史——新装与升级一律
  走模块 tag，不再按整仓 tag 取版
- 升级为受守护形态：装时基线戳记（本地判脏）、破坏性模型变更拒绝、
  配置值保留、失败恢复升级前状态——详见 mooth 仓
  [upgrade-module 文档](https://github.com/gomooth/mooth/blob/main/docs/upgrade-module.md)
- 破坏性模型变更（字段删除/改名、既有字段类型或 tag 变化）无自动升级
  路径——版本演进遵循模型只加不改，破坏性变更须 remove+重装并自行迁移
- 模块错误码为 6 位段（rbac: 101xxx）——与使用者自建模块（5 位）位数级隔离

## 模块声明

每个市场模块根带 `.mooth-module.toml`（安装前置特征声明）——安装器据此对拍
目标模板仓能力，缺失即拒绝安装（不产出编译不过的工程）。

## 与本仓协作

- 模板仓 main 演进 → 本仓 `mooth sync-market` 一条命令推进基线：克隆上游 →
  基线覆盖与删除（overlay 声明的市场自有文件永不触碰）→ 清单重生成 →
  tidy/build/test 全量验证 → 锚自检 → **全绿才落一笔基线推进提交**；
  `mooth sync-market --check` 漂移守护（基线纪律分叉=非零退出，落后=报告）
- 发布模块前先跑一次同步，tag message 记「基线 = 模板仓@<短sha>」
- 市场新增自有文件（新模块、仓私有测试、README 改写）先进 `.mooth/market.toml`
  的 overlay 清单再提交——同步永不触碰这些路径；`modules/` 下模块树有硬
  保护，overlay 清单损坏时同步中止报告，绝不静默删除。现散在仓根的
  `.mooth-index.toml` / `.mooth-market.toml` 由下一次 `mooth sync-market`
  迁入 `.mooth/`
- 同步失败保留现场、不落提交：修复后重跑，或 `git clean -fd &&
  git checkout -- .` 重置（前者清未跟踪落盘、后者还原跟踪改动）后重跑
- 本仓 CI 口径：`make fmt/vet/test` 全绿 + archtest 全红线守护
