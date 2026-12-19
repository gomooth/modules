# init：初始化新项目（仓外命令）

把官方模板仓克隆成可开发的新 Go 项目。**在模板仓之外执行**——本模板的
使用者要用它从零起项目；本仓维护者本就不用它。

## 何时用

- 目标目录尚不存在：`mooth init server-api` 在当前目录下创建；
- 或目标为空目录：`cd <空目录> && mooth init`（容忍 `.DS_Store` 等 OS 垃圾，
  克隆前自动清扫）。

## 调用形态

```bash
mooth init server-api                  # 指定目录形态
mooth init                             # 当前目录形态（cwd 须空）
mooth init server-api --tag v0.4.0     # 钉版（缺省=最新 tag，语义版本序）
mooth init server-api --branch main    # 走分支 HEAD（与 --tag 互斥）
mooth init server-api --source /path/to/template-clone   # 离线（本地模板仓克隆）
```

## 行为链（一条命令全含，无生成后收尾）

克隆 → 剥离模板 `.git` 重立（分支 main）→ 写 `.mooth/origin` 装自基线 →
剥离模板 `CHANGELOG.md`（模板的变更记录经 `mooth upgrade-template` 报告展示）→
`cp storage/config/config.example.toml → config.toml`（本地配置，不入 git），同时
生成同目录 `.env`（随机 `SECRET`、`ENCRYPTION_KEY`、`ADMIN_PASSWORD` 与
`QST_APP_ENV=local`，权限 0600、不入 git；结束时提示管理员密码见 `.env`）→
首次提交 → `go build ./...` 与 `go vet ./...` 编译自检 → 下一步指引。

## 要点

- **装自基线**：init 出生的仓首次 `mooth upgrade-template` 直接走标准升级，
  无首跑确认（手工 clone 的存量仓才走首跑对拍补建基线）；
- **失败二分**：前置失败（git 身份未配置/旗标互斥/目录非空）零写盘；
  结构性失败（克隆/基线写入/结构版本不配套）自动清理（用户预建目录保留）；
  编译失败（依赖拉取等环境问题）保留项目并给 GOPROXY 指引；
- **remote 不代设**：首提后由使用者自己 `git remote add origin`；
- **结构版本不配套**（模板新于 mooth）硬报错给重装指令——先
  `go install github.com/gomooth/mooth@latest`，或 `--tag` 钉配套旧版。
