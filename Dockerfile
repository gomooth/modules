
FROM golang:1.27-alpine AS builder

# 镜像站参数：构建节点对缺省镜像站不可达时以 --build-arg APK_MIRROR=<镜像站> 覆盖；
# 空串会把源替换成失效值，先校验再替换
ARG APK_MIRROR=mirrors.ustc.edu.cn
RUN set -eux \
    && test -n "$APK_MIRROR" \
    && sed -i "s|dl-cdn.alpinelinux.org|${APK_MIRROR}|g" /etc/apk/repositories \
    # 另一种缺省源写法一并对齐（先长后短：长串含短串，顺序不可颠倒）
    && sed -i "s|cdn.alpinelinux.org|${APK_MIRROR}/alpine|g" /etc/apk/repositories \
    # git 供版本注入取值，基础镜像不带
    && apk add upx make git

# 先锁文件：go.mod / go.sum 不变时命中模块缓存层，源码改动不重拉依赖
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod GOPROXY=https://goproxy.cn go mod download
COPY . /src

# 版本变量注入（与 make build 同口径：镜像内 /healthz 与 -version 不再
# 恒 unknown）；默认取 git tag（构建参数可覆盖）。
# 纯 Go 构建：CGO_ENABLED=0 显式声明（sqlite 开箱可用，无需 gcc）
# cache mount：模块与编译缓存落构建缓存卷，改源码重建只编译变化部分
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    set -ex \
    && VERSION=$(git describe --tags --abbrev=0 2>/dev/null || echo "${VERSION}") \
    && GIT_COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo "unknown") \
    && BUILD_TIME=$(date -u +"%Y-%m-%d %H:%M:%S") \
    && GOPROXY=https://goproxy.cn CGO_ENABLED=0 go build -trimpath -ldflags="-s -w -X main.version=$VERSION -X 'main.buildTime=$BUILD_TIME' -X main.gitCommit=$GIT_COMMIT" -o ./bin/main ./cmd/server \
    && upx ./bin/main


FROM alpine:3.24
# 镜像站参数：同构建阶段
ARG APK_MIRROR=mirrors.ustc.edu.cn
RUN set -eux \
    && test -n "$APK_MIRROR" \
    && sed -i "s|dl-cdn.alpinelinux.org|${APK_MIRROR}|g" /etc/apk/repositories \
    # 设置时区为上海
    && apk add tzdata \
    && cp /usr/share/zoneinfo/Asia/Shanghai /etc/localtime \
    && echo "Asia/Shanghai" > /etc/timezone \
    && apk del tzdata \
    # 创建相关目录
    && mkdir -p /app/config /app/storage/logs /app/storage/db

EXPOSE 8000 8001 8002

ENV CONF="config/config.toml"
ENV MODE="all"
# 环境标识（启动期输入）：镜像缺省按生产形态起；本地调试 -e ENV=local 覆盖
ENV ENV="prod"

COPY --from=builder /src/bin /app
WORKDIR /app

RUN set -eux \
    # 创建运行用户
    && addgroup -S www \
    && adduser -u 65530 -S www -G www \
    && chown -R www:www /app

USER 65530

CMD ["sh", "-c", "exec ./main -conf ${CONF} -mode ${MODE} -env=${ENV}"]
