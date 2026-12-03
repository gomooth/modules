# 模板平台升级指南

`mooth upgrade-template` 把上游模板（quick-server-template）的演化送达你的项目，全程受守护：你对平台代码的修改永不被静默覆盖，编译自检失败自动恢复升级前状态。

## 什么时候需要升级

模板上游持续演化（安全修复、平台能力、词条补全）。你的项目与上游零 git 关系（clone 起手式已断开），这条命令就是你的升级通道。

## 快速开始

```bash
mooth upgrade-template --dry-run    # 预演：只看会变什么，零写盘
mooth upgrade-template              # 升级到上游最新 tag
mooth upgrade-template --tag v0.2.0 # 升级到指定 tag
```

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

## 本地修改的出路

升级前对平台文件的本地修改（判脏）不会被覆盖，三选一：

- **默认跳过**：修改保留，报告列明未接收的文件
- `--merge`：逐文件 git 三方合并——冲突时标记留在工作区，用你自己的 git 流程解决
- `--force`：显式放弃本地修改（已提交的形态可事后 cherry-pick 捞回）

市场模块在任何旗标下都不被触碰（包括 `--force`）。

## 首跑对拍（无基线记录时）

第一次运行（仓根无 `.mooth-origin`）：与上游 HEAD 全量对拍并列出接收清单，**加 `--yes` 确认后执行**（确认前零写盘）。共有差异会全量对齐——包括你 clone 后提交过的本地修改（对拍区分不了改动来源，执行后可用 git 恢复）。

- 你加在平台目录里的自有文件：保留不动
- 上游新模板模块：默认跳过（不复活优先——区分不了你是删过还是没装过）；想接收显式指定：

```bash
mooth upgrade-template --receive-module notify
```

`--receive-module` 在后续的标准升级中同样有效（首跑跳过的模块后续升级默认仍不复活）。

## 基线与版本

- 仓根 `.mooth-origin` 记录装自版本（单行 `TEMPLATE_REF <sha> <tag|branch>`），升级成功自动推进
- 升级报告落盘 `storage/logs/upgrade-template-*.log`（留痕可查）

## 常见问题

**报「工作树有未提交改动」**——升级会重写平台文件，先 commit 再升级（`--dry-run` 预演不受限）。

**报「模块名为 xxx 非 server-api」**——模块改名暂不支持（三方判等以 import 前缀一致为前提），请保留模板模块名。

**报「模板仓结构 TEMPLATE_LAYOUT_Vx 高于本 mooth 支持」**——先升级 mooth 本身：

```bash
go install github.com/gomooth/mooth@latest
```

**编译自检失败自动恢复了吗**——是。失败时逐文件恢复升级前形态，`.mooth-origin` 不推进，可安全重试。
