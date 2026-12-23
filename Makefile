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
	$(GO_BUILD) -ldflags="-X 'main.version=${VERSION}' -X 'main.buildTime=${BUILD_TIME}' -X 'main.gitCommit=${GIT_COMMIT}'" -o $(BINARY_NAME) ./cmd/server

# 闸门态测试（提交前、收口、终审、CI test job 共用；-count=1 禁用测试结果缓存）
test:
	$(TEST_RUNNER) -- go test ./... -count=1

# 开发态测试（迭代用；未改包命中结果缓存，秒回）
test-dev:
	$(TEST_RUNNER) -- go test ./...

# 轻档全量测试（-short 跳过重档；mooth 收尾同款口径）
test-short:
	$(TEST_RUNNER) -- go test -short ./...

# 格式化（gofmt 超集：格式 + import 三段归位——std/三方/本项目，段内混排即不合规范）
# 只扫 git 眼中的 Go 文件（跟踪 + 未跟踪未忽略；忽略路径不进——依赖缓存落项目内时不被误改写）
fmt:
	@command -v goimports >/dev/null 2>&1 || { echo "未安装 goimports：go install golang.org/x/tools/cmd/goimports@latest"; exit 1; }
	goimports -local server-api -w $$(git ls-files -co --exclude-standard -- '*.go')

# go vet（CI gate:windows 交叉编译门同款；本地门禁由 make lint 覆盖）
vet:
	$(GO_CMD) vet ./...

# 静态检查门禁（golangci-lint 默认五件含 govet；pre-commit / CI gate 同款）
# 首次运行需下载并编译，分钟级；之后热跑约 10 秒
lint:
	$(GOLANGCI) run

# 启用 pre-commit 本地闸（一次性 opt-in；跳过某次提交用 git commit --no-verify）
hooks:
	git config core.hooksPath .githooks
	@echo "pre-commit 本地闸已启用（.githooks/pre-commit；紧急提交可 git commit --no-verify 跳过）"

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
