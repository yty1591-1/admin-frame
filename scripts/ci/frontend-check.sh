#!/usr/bin/env bash
# 前端必跑门禁唯一入口（CI-18）。
#
# 消费者（必须同时存在，CI-16 parity 校验）：
#   - .github/workflows/ci.yml 的 frontend job
#   - Gitee Go 三个流水线的「前端门禁」step（bash scripts/ci/gitee-job.sh frontend）
#   - 本地 make frontend-check（刻意不并入 make ci：pnpm install 依赖网络且耗时数分钟）
#
# 判定口径与 CI 完全一致；任何一步非 0 即整体失败。
# 用法: bash scripts/ci/frontend-check.sh
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}/frontend"

if ! command -v pnpm >/dev/null 2>&1; then
  echo "error: pnpm not found (frontend/package.json 要求 pnpm@11；可用 corepack enable 启用)" >&2
  exit 1
fi

echo "==> [1/14] pnpm install --frozen-lockfile"
pnpm install --frozen-lockfile

# FE-G-07：npmmirror 未实现 audit endpoint，显式指向 npmjs 官方 registry；
# 只审生产依赖且以 high 为阈值，避免把 dev-only 的中危噪声带进阻断。
echo "==> [2/14] pnpm audit --prod --audit-level=high（FE-G-07）"
pnpm audit --prod --audit-level=high --registry=https://registry.npmjs.org

echo "==> [3/14] pnpm lint（oxlint/oxfmt/eslint/stylelint 全量，非 staged）"
pnpm lint

# FE-SEC-01：v-html 已由 vue/no-v-html=error 兜住，这里额外扫 DOM 出口与 window.open。
echo "==> [4/14] check-frontend-security.sh（FE-S-01）"
bash "${ROOT}/scripts/ci/check-frontend-security.sh"

# FE-SEC-02：静态件安全头（5 项 + CSP Report-Only），实机 curl 取证随发布流水线补。
echo "==> [5/14] check-frontend-headers.sh（FE-S-02）"
bash "${ROOT}/scripts/ci/check-frontend-headers.sh"

echo "==> [6/14] pnpm check:cspell（含 **/*.vue 模板，FE-G-04）"
pnpm check:cspell

# 依赖检查与循环依赖检查此前恒 exit 0，这里接入是 FE-G-02 的消费者。
echo "==> [7/14] pnpm check:dep"
pnpm check:dep

echo "==> [8/14] pnpm check:circular"
pnpm check:circular

echo "==> [9/14] pnpm check:type（32 个包 + 2 个 app，FE-G-05）"
pnpm check:type

# 根 vitest 覆盖 packages/internal/scripts；两个 app 各自一份配置，
# 因为 `#/` 别名与覆盖率阈值必须按应用隔离（FE-G-06）。
echo "==> [10/14] pnpm test:unit（根 + web-admin + web-biz + web-config，含覆盖率阈值）"
pnpm test:unit

echo "==> [11/14] check-frontend-gates.sh（apps 冒烟用例与覆盖率门禁，FE-G-06）"
bash "${ROOT}/scripts/ci/check-frontend-gates.sh"

# FE-B-02：镜像 Dockerfile 双 target、版本钉死、build arg 白名单。
echo "==> [12/14] check-frontend-dockerfile.sh（FE-B-02）"
bash "${ROOT}/scripts/ci/check-frontend-dockerfile.sh"

# 把提交号显式传给构建：turbo 的 globalEnv 会把它纳入缓存键，
# 避免命中旧缓存时产物 meta 里的 SHA 与当前提交不一致（FE-B-01）。
export VITE_APP_GIT_SHA="${VITE_APP_GIT_SHA:-$(git -C "${ROOT}" rev-parse HEAD 2>/dev/null || echo unknown)}"
echo "==> [13/14] pnpm build:admin && pnpm build:biz && pnpm build:config（SHA=${VITE_APP_GIT_SHA}）"
pnpm build:admin
pnpm build:biz
pnpm build:config

# 构建产物必须带版本与提交 SHA，线上排障可直接 curl 首页反查（FE-B-01）。
echo "==> [14/14] check-frontend-build-meta.sh（SHA / 版本 / 构建时间 meta，FE-B-01）"
bash "${ROOT}/scripts/ci/check-frontend-build-meta.sh"

echo "==> frontend gates passed"
