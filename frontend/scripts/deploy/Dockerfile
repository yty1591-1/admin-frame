# syntax=docker/dockerfile:1.7

# FE-B-02：单 Dockerfile 三 target（web-admin / web-biz / web-config）。
# 版本钉死：NODE_VERSION 与 frontend/.node-version 一致，PNPM_VERSION 与 packageManager 一致；
# 两者由 scripts/ci/check-frontend-dockerfile.sh 校验，且只允许 NODE_VERSION / PNPM_VERSION / GIT_SHA 三个 build arg。
# 禁止任何 VITE_* / 密钥类 build arg：前端构建变量走 .env 白名单或运行时注入（FE-B-05 / FE-23）。

ARG NODE_VERSION=24.16.0
ARG PNPM_VERSION=11.16.0
# 提交 SHA 由发布流水线注入（--build-arg GIT_SHA=$GITHUB_SHA），写入产物 meta；
# 非密钥，允许出现在 build arg，但必须为 40 位十六进制（见 check-frontend-dockerfile.sh）。
ARG GIT_SHA=unknown

# 构建阶段固定在 BUILDPLATFORM（runner 原生架构，通常 amd64）。
#
# 前端产物是纯静态文件（html/js/css），与目标架构无关，不需要按 arm64 再编译一次。
# 不做这个固定的后果：buildx 为 linux/arm64 构建时会用 QEMU 模拟 arm64，
# `pnpm install` + `turbo build` + vite 全在模拟器里跑一遍 —— 2026-11-29 Gitea
# run #38 实测前端镜像卡在 vite `transforming...` 超过 40 分钟，
# 最终被 job 的 45 分钟 timeout 杀掉（amd64 分支同样时间内早已构建完成）。
# 只固定构建阶段；运行阶段（nginx）仍按 TARGETARCH 取对应架构的基础镜像。
FROM --platform=$BUILDPLATFORM node:${NODE_VERSION}-alpine AS base

ENV PNPM_HOME=/pnpm \
    PATH=$PNPM_HOME:$PATH \
    CI=true \
    NODE_OPTIONS=--max-old-space-size=8192 \
    TZ=Asia/Shanghai

# 直接钉 pnpm 版本，避免镜像内 corepack 随 Node 版本漂移。
RUN npm i -g pnpm@${PNPM_VERSION}

WORKDIR /app

FROM base AS build

ARG GIT_SHA
ENV GITHUB_SHA=$GIT_SHA
ENV VITE_APP_GIT_SHA=$GIT_SHA

COPY . .
RUN --mount=type=cache,id=pnpm,target=/pnpm/store pnpm install --frozen-lockfile
RUN pnpm run build
# 产物 meta 里的 SHA 必须与注入值一致（未注入时跳过，由 CI 的 --build-arg 保证）。
RUN if [ "$GIT_SHA" != "unknown" ]; then echo "$GIT_SHA" | grep -qE '^[0-9a-f]{40}$' || { echo "GIT_SHA must be 40 hex chars" >&2; exit 1; }; fi
RUN test -f apps/web-admin/dist/index.html \
    && test -f apps/web-biz/dist/index.html \
    && test -f apps/web-config/dist/index.html

# 运行基座：先升级 OS 包再分发出三个 target（RELS-06）。
#
# 为什么必须显式 upgrade：Trivy 扫的是**基础镜像里的 OS 包**，而 `nginx:stable-alpine`
# 这个 tag 的重新发布节奏与 alpine 仓库的补丁节奏不同步。2026-11-29 run #39 实测：
# 镜像内 `libxml2-2.13.9-r3` 命中 5 个 HIGH（CVE-2026-11979 / 86138 / 86139 /
# 86140 / 86142 / 86143），而 alpine v3.24 仓库早已有 `2.13.9-r5`，`apk policy`
# 显示可升级 —— 即「官方 tag 落后于补丁」。不升级就会一直被扫描门禁拦下。
#
# 不使用 `apk add libxml2=<ver>` 这类精确钉版本：补丁号会随上游漂移，钉死会让
# 下次补丁发布时又变红。`apk upgrade` 取当前仓库最新，扫描门禁（CRITICAL,HIGH
# 命中即失败）才是真正的回归防线 —— 不能为了「稳定」而放过已知高危。
FROM nginx:stable-alpine AS nginx-base

ARG APK_CACHE_BUSTER=unknown
RUN echo "Refreshing Alpine packages for build ${APK_CACHE_BUSTER}" \
    && apk upgrade --no-cache \
    && rm -rf /etc/nginx/conf.d/default.conf

FROM nginx-base AS web-admin

COPY --from=build /app/apps/web-admin/dist /usr/share/nginx/html
COPY --from=build /app/scripts/deploy/nginx.conf /etc/nginx/nginx.conf
COPY --from=build /app/scripts/deploy/security-headers.conf /etc/nginx/security-headers.conf
RUN echo "types { application/javascript js mjs; }" > /etc/nginx/conf.d/mjs.conf

EXPOSE 8080
CMD ["nginx", "-g", "daemon off;"]

FROM nginx-base AS web-biz

COPY --from=build /app/apps/web-biz/dist /usr/share/nginx/html
COPY --from=build /app/scripts/deploy/nginx.conf /etc/nginx/nginx.conf
COPY --from=build /app/scripts/deploy/security-headers.conf /etc/nginx/security-headers.conf
RUN echo "types { application/javascript js mjs; }" > /etc/nginx/conf.d/mjs.conf

EXPOSE 8080
CMD ["nginx", "-g", "daemon off;"]

FROM nginx-base AS web-config

COPY --from=build /app/apps/web-config/dist /usr/share/nginx/html
COPY --from=build /app/scripts/deploy/nginx.conf /etc/nginx/nginx.conf
COPY --from=build /app/scripts/deploy/security-headers.conf /etc/nginx/security-headers.conf
RUN echo "types { application/javascript js mjs; }" > /etc/nginx/conf.d/mjs.conf

EXPOSE 8080
CMD ["nginx", "-g", "daemon off;"]

# 兼容旧默认 target；本地脚本与新流水线必须显式 --target web-admin / web-biz / web-config。
FROM web-admin AS production
