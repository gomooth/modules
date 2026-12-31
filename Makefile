# 版本号设置：优先使用命令行 `version=v1.0` 传入的版本，否则使用 Git Tag 或默认值
VERSION ?= $(if $(filter-out undefined default,$(origin version)),$(version),$(shell git describe --tags --abbrev=0 2>/dev/null || echo "dev"))
GIT_COMMIT ?= $(shell git rev-parse --short HEAD)
BUILD_TIME ?= $(shell date -u +"%Y-%m-%d %H:%M:%S")

GO_CMD=go
# 测试入口统一经资源协调器启动（本地分档协调并发与缓存盘卫生、给 go test 注入测试二进制缓存与 strip；CI 态自动只透传）
TEST_RUNNER=$(GO_CMD) run ./testhelper/testrun
# golangci-lint 版本单点（钩子与 CI gate 都经 make lint；升版本只改这里）
GOLANGCI_VERSION ?= v2.15.0
GOLANGCI=$(GO_CMD) run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_VERSION)
GO_BUILD=$(GO_CMD) build
GO_BUILD_COMPRESSION=$(GO_BUILD) -ldflags="-s -w -X 'main.version=${VERSION}' -X 'main.buildTime=${BUILD_TIME}' -X 'main.gitCommit=${GIT_COMMIT}'"
BINARY_NAME=main

# 平台检测和设置
UNAME_S := $(shell uname -s)
ifeq ($(UNAME_S),Darwin)
    CURRENT_OS = darwin
    BINARY_NAME = main
else ifeq ($(UNAME_S),Linux)
    CURRENT_OS = linux
    BINARY_NAME = main
else
    CURRENT_OS = windows
    BINARY_NAME = main.exe
endif

build:
	@test -n "$$(git config core.hooksPath)" || echo "提示：未启用本地闸（一次性启用：make hooks）"
	$(GO_BUILD) -ldflags="-X 'main.version=${VERSION}' -X 'main.buildTime=${BUILD_TIME}' -X 'main.gitCommit=${GIT_COMMIT}'" -o $(BINARY_NAME) ./cmd/server

# 闸门态测试（提交前 / 发版前共用；-count=1 禁用测试结果缓存）
test:
	$(TEST_RUNNER) -- go test ./... -count=1

# 开发态测试（迭代用；未改包命中结果缓存，秒回）
test-dev:
	$(TEST_RUNNER) -- go test ./...

# 轻档全量测试（-short 跳过重档；mooth 收尾同款口径）
test-short:
	$(TEST_RUNNER) -- go test -short ./...

# Go 文件集（fmt / fmt-check 同源）：只扫 git 眼中的 Go 文件（跟踪 + 未跟踪未忽略；
# 忽略路径不进——依赖缓存落项目内时不被误改写）
GO_FILES := $$(git ls-files -co --exclude-standard -- '*.go')

# 格式化（gofmt 超集：格式 + import 三段归位——std/三方/本项目，段内混排即不合规范）
fmt:
	@command -v goimports >/dev/null 2>&1 || { echo "未安装 goimports：go install golang.org/x/tools/cmd/goimports@latest"; exit 1; }
	goimports -local server-api -w $(GO_FILES)

# 格式门（只检查零写盘）：CI gate / pre-push / make gate 三方共用的唯一口径。
# 输出即不合规范的文件清单，非空即失败（recipe 退出 1、make 进程按 GNU make
# 约定以 2 退出；消费方只判非零）
fmt-check:
	@command -v goimports >/dev/null 2>&1 || { echo "未安装 goimports：go install golang.org/x/tools/cmd/goimports@latest"; exit 1; }
	@files="$(GO_FILES)"; [ -z "$$files" ] && exit 0; \
	out=$$(goimports -l -local server-api $$files) || { echo "goimports 检查失败（见上方输出）"; exit 1; }; \
	if [ -n "$$out" ]; then echo "$$out"; echo "格式不合规范（修复：make fmt）"; exit 1; fi

# 统一门（与 CI gate job 同构三步）：格式 → 静态检查 → 单测档（闸门态）。
# 发版前必跑；mooth release-template 调此目标。
# 单测步带 -count=1：与 make test 同为闸门态——读 git 索引的守护测试
# （TestOnlyExampleConfigTracked）索引状态不在测试缓存键内，放行缓存即回放旧结果；
# test-short 是开发态（mooth 收尾 / 本地迭代）带缓存，不作门禁
gate: fmt-check lint
	$(TEST_RUNNER) -- go test -short ./... -count=1

# go vet（CI gate:windows 交叉编译门同款；本地门禁由 make lint 覆盖）
vet:
	$(GO_CMD) vet ./...

# 静态检查门禁（golangci-lint 默认五件含 govet；pre-commit / CI gate 同款）
# 首次运行需下载并编译，分钟级；之后热跑约 10 秒
lint:
	$(GOLANGCI) run

# 启用本地闸（pre-commit 三步 + pre-push 格式门；一次性 opt-in；紧急提交/推送用 --no-verify 跳过）
hooks:
	git config core.hooksPath .githooks
	@echo "pre-commit 三步 + pre-push 格式门已启用（.githooks/；紧急提交 git commit --no-verify、紧急推送 git push --no-verify 跳过）"

# 构建当前平台
build\:linux:
	#CGO_ENABLED=1 CC=x86_64-linux-musl-gcc CGO_LDFLAGS="-static" GOOS=linux GOARCH=amd64 $(GO_BUILD_COMPRESSION) -o $(BINARY_NAME) && upx $(BINARY_NAME)
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 $(GO_BUILD_COMPRESSION) -o $(BINARY_NAME) ./cmd/server && upx $(BINARY_NAME)
	mkdir -p .dist .dist.qa
	mv $(BINARY_NAME) .dist
	cp -p .dist/$(BINARY_NAME) .dist.qa

docker:
	docker build . -t server-api:0.0.1

# 生成前端 TS 类型（tygo；产物在 storage/.gen/，不入 git）
gen\:types:
	go run github.com/gzuidhof/tygo@v0.2.21 generate

# 清理构建产物
clean:
	rm -rf .dist .dist.qa $(BINARY_NAME) $(BINARY_NAME).exe

.PHONY: build test test-dev test-short fmt fmt-check gate vet lint hooks build\:linux docker gen\:types clean
