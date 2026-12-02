# syntax=docker/dockerfile:1
# RELS：禁止 :latest；基础镜像钉扎 minor；生产推送推荐锁定 digest。

# 构建阶段固定在 BUILDPLATFORM（runner 原生架构），按 TARGETOS/TARGETARCH 交叉编译，
# 多架构（amd64/arm64）构建无需逐架构 QEMU 编译 Go 代码。
FROM --platform=$BUILDPLATFORM golang:1.27-alpine3.24 AS builder
WORKDIR /src
RUN apk add --no-cache ca-certificates git
# 模块代理在 builder 里默认走官方源，国内/受限网络会成片
# `Get "https://proxy.golang.org/...": unexpected EOF`（2026-11-30 本地 ci-full
# 镜像扫描阶段实测），与仓库其他位置统一改用 goproxy.cn。构建时可覆盖：
#   docker build --build-arg GOPROXY=https://proxy.golang.org,direct ...
# 多阶段间不继承 ENV，故用 ARG + ENV 只作用于本阶段。
ARG GOPROXY=https://goproxy.cn,direct
ENV GOPROXY=${GOPROXY}
COPY go.mod go.sum ./
RUN go mod download
COPY . .
ARG CMD=admin-api
ARG VERSION=dev
ARG COMMIT=none
ARG BUILD_TIME=unknown
ARG TARGETOS=linux
ARG TARGETARCH=amd64
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build \
  -ldflags="-s -w -X main.version=${VERSION} -X main.commit=${COMMIT} -X main.buildTime=${BUILD_TIME}" \
  -o /out/app ./cmd/${CMD}

FROM alpine:3.24 AS runtime
# CI-23：基础镜像 tag 的重发布节奏落后于 alpine 仓库补丁节奏；运行镜像必须先
# 升级系统包，否则 Trivy（CRITICAL,HIGH 命中即失败）会被已修复的旧包拦下。
RUN apk upgrade --no-cache \
  && adduser -D -u 10001 appuser \
  && apk add --no-cache ca-certificates tzdata wget curl \
  && mkdir -p /app/configs
WORKDIR /app
COPY --from=builder /out/app /app/app
# M3：configs/ 已零跟踪（CFG-01）；保留空目录供运维挂载调试文件，不打包样例。
COPY migrations /app/migrations
USER appuser
EXPOSE 8080
HEALTHCHECK --interval=30s --timeout=3s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz || exit 1
ENTRYPOINT ["/app/app"]

FROM runtime AS admin-api
FROM runtime AS biz-api
FROM runtime AS c-api
FROM runtime AS worker
FROM runtime AS config-api
FROM runtime AS robot-tunnel
# 迁移 Job 专用镜像（ENT-05 T7）；与 API 共用运行时基座与迁移文件。
FROM runtime AS migrate
