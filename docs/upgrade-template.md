# 模板平台升级指南

`mooth upgrade-template` 把上游模板（quick-server-template）的演化送达你的项目，全程受守护：你对平台代码的修改永不被静默覆盖，编译自检失败自动恢复升级前状态。

## 什么时候需要升级

模板上游持续演化（安全修复、平台能力、词条补全）。你的项目与上游零 git 关系（clone 起手式已断开），这条命令就是你的升级通道。

## 快速开始

```bash
mooth upgrade-template --dry-run    # 预演：只看会变什么，零写盘（报告也不落盘）
mooth upgrade-template              # 升级到上游最新 tag
mooth upgrade-template --tag v0.2.0 # 升级到指定 tag
```

预演与实际执行同样要求工作树没有未提交改动——上次升级后还没提交时，先提交或用 git 恢复再运行。

## 升级会发生什么

| 内容 | 处理 |
|---|---|
| 平台壳（internal/ shared/ cmd/ 及根文件） | 你没改过的文件机械更新（含上游删除同步） |
| 模板自带模块（account/system/example） | 同平台壳——安全修复与词条演化送达 |
| **你自己写的模块** | **永不触碰** |
| **市场安装的模块** | **永不触碰**（升级走 `mooth upgrade-module`） |
| modules/modules.go | 不合并，按你的模块树重生成 |
| go.mod | 依赖并集（上游升版本优先；你的自有依赖保留） |
| storage/config/config.toml | 既有段零触碰（注释保值），新增段按默认值补 |
| **项目权威文件**（`CHANGELOG.md`、`CLAUDE.md`、`README.md`、`LICENSE.md`、`.claude/rules/project/**`） | **永不接收、永不复活**；上游改过只在报告提示，上游版副本落 `.mooth/upgrade/upstream/<时间戳>/` |
| `.gitignore` | 你和上游都改过时先自动三方合并，干净即接收、冲突才进判脏 |
| `.claude/CLAUDE.md`、`.claude/rules/`（顶层）、`.claude/skills/` | 平台权威——同平台壳：你没改过的文件机械更新 |

## 本地修改的出路

判脏只看**本地与上游都改过**的文件。你本地改过而上游没动的文件（例如自己接的引擎接线）原样保留，`--merge` 与 `--force` 都不触碰，报告单列「本地改动保留」；接收数只统计上游真实变更的文件；备份以会被改写的文件为主，go.mod、go.sum 与模块清单恒入备份（护恢复链，即便本次未变更）。双边都改过的文件三选一：

- **默认跳过**：修改保留，报告列明未接收的文件。基线随升级照常推进——这些文件在下次升级里归入「本地改动保留」、不再提示，上游那次演化要在**同一次升级**里用 `--merge` 或 `--force` 处理，错过就得手工对拍
- `--merge`：逐文件 git 三方合并——冲突时标记留在工作区，用你自己的 git 流程解决。此时合并结果已落盘、基线照常推进，命令以**非零退出码**结束：解决冲突后提交即可，下次升级不会再提示这些文件
- `--force`：改用上游版，放弃这些文件的本地修改，已提交的形态可事后 cherry-pick 捞回；作用于平台权威与追加友好文件（项目权威文件不受影响）

市场模块在任何旗标下都不被触碰（包括 `--force`）。会被改写的文件升级前备份到 `.mooth/upgrade/backup/`——`storage/config/config.toml` 含数据库口令等密钥，不入备份（配置回放的追加靠截回原长度撤销）。

## 文件所有权

升级按三类所有权处置文件：**平台权威**（平台壳、模板自带模块、`.claude/CLAUDE.md`、`.claude/rules/` 顶层、`.claude/skills/`）随上游演化，你没改过的文件机械更新；**项目权威**（`CHANGELOG.md`、`CLAUDE.md`、`README.md`、`LICENSE.md`、`.claude/rules/project/`）归你，永不接收、永不复活；追加友好文件只有 `.gitignore`（双边改过先自动三方合并，干净即接收、冲突才进判脏）；`go.mod` 走依赖并集、`storage/config/config.toml` 走段落追加，两者都不进判脏。项目专属编码约定放 `.claude/rules/project/*.md`（带 `paths:` frontmatter 的文件编辑匹配路径时自动注入），升级永不触碰。

## 首跑对拍（无基线记录时）

第一次运行（仓根无 `.mooth/origin`，旧布局为根 `.mooth-origin`）：与上游 HEAD 全量对拍并列出接收清单，**加 `--yes` 确认后执行**（确认前零写盘）。共有差异会全量对齐——包括你 clone 后提交过的本地修改（对拍区分不了改动来源，执行后可用 git 恢复）。项目权威文件（`CLAUDE.md`、`CHANGELOG.md`、`README.md`、`LICENSE.md`、`.claude/rules/project/`）在任何流程下都不会被覆盖。

本节仅适用于手工 clone 起项目的仓——`mooth init` 初始化的仓基线出生即立
（`.mooth/origin` 指向所装 tag），首次升级直接走下面的标准流程、无需确认。

- 你加在平台目录里的自有文件：保留不动
- 上游新模板模块：默认跳过（不复活优先——区分不了你是删过还是没装过）；想接收显式指定：

```bash
mooth upgrade-template --receive-module notify
```

`--receive-module` 在后续的标准升级中同样有效（首跑跳过的模块后续升级默认仍不复活）。

## 基线与版本

- `.mooth/origin` 记录装自版本（单行 `TEMPLATE_REF <sha> <tag|branch>`）；升级成功时自动推进，并把旧布局的根 `.mooth-origin` 迁入
- 升级报告落盘 `storage/logs/upgrade-template-*.log`（留痕可查；预演只打到终端，不落盘）
- 上游改过而未接收的项目权威文件，上游版副本落 `.mooth/upgrade/upstream/<时间戳>/`（预演不落盘）
- **降级防护**：目标版本低于已装基线时拒绝升级（上游删掉了较高的 tag、或 `--tag` 指向了旧版本）——升级不做降级；确认要回到旧版本才加 `--allow-downgrade`（`--dry-run` 同样受这项检查）

## 常见问题

**报「工作树有未提交改动」**——升级会重写平台文件，先 commit 再升级（`--dry-run` 预演同样受限）。

**报「模块名为 xxx 非 server-api」**——模块改名暂不支持（三方判等以 import 前缀一致为前提），请保留模板模块名。

**报「模板仓结构 TEMPLATE_LAYOUT_Vx 高于本 mooth 支持」**——先升级 mooth 本身：

```bash
go install github.com/gomooth/mooth@latest
```

**编译自检失败自动恢复了吗**——是。失败时逐文件恢复升级前形态，`.mooth/origin` 不推进，可安全重试。
