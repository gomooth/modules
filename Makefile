# 版本号设置：优先使用命令行 `version=v1.0` 传入的版本，否则使用 Git Tag 或默认值
VERSION ?= $(if $(filter-out undefined default,$(origin version)),$(version),$(shell git describe --tags --abbrev=0 2>/dev/null || echo "dev"))
GIT_COMMIT ?= $(shell git rev-parse --short HEAD)
BUILD_TIME ?= $(shell date -u +"%Y-%m-%d %H:%M:%S")

GO_CMD=go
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

# 本地与 CI 共用测试口径（含 archtest 守护测试）
test:
	$(GO_CMD) test ./... -count=1

# 格式化（gofmt 超集：格式 + import 三段归位——std/三方/本项目，段内混排即不合规范）
fmt:
	@command -v goimports >/dev/null 2>&1 || { echo "未安装 goimports：go install golang.org/x/tools/cmd/goimports@latest"; exit 1; }
	goimports -local server-api -w .

# 静态检查（CI gate job 同款）
vet:
	$(GO_CMD) vet ./...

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
