
FROM golang:1.27-alpine AS builder

RUN set -eux \
    && sed -i 's/dl-cdn.alpinelinux.org/mirrors.ustc.edu.cn/g' /etc/apk/repositories \
    # git 供版本注入取值，基础镜像不带
    && apk add upx make gcc musl-dev git

COPY . /src
WORKDIR /src

# 版本变量注入（与 make build 同口径：镜像内 /healthz 与 -version 不再
# 恒 unknown）；默认取 git tag（构建参数可覆盖）
ARG VERSION=dev
RUN set -ex \
    && VERSION=$(git describe --tags --abbrev=0 2>/dev/null || echo "${VERSION}") \
    && GIT_COMMIT=$(git rev-parse --short HEAD 2>/dev/null || echo "unknown") \
    && BUILD_TIME=$(date -u +"%Y-%m-%d %H:%M:%S") \
    && GOPROXY=https://goproxy.cn go build -ldflags="-s -w -X main.version=$VERSION -X 'main.buildTime=$BUILD_TIME' -X main.gitCommit=$GIT_COMMIT" -o ./bin/main ./cmd/server \
    && upx ./bin/main


FROM alpine:3.24
RUN set -eux \
    && sed -i 's/dl-cdn.alpinelinux.org/mirrors.ustc.edu.cn/g' /etc/apk/repositories \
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
