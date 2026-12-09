#!/usr/bin/env bash
# 多平台单 job 入口（Gitee / GitLab / 自建 runner；对齐各 STANDARDS 门禁）。
# 用法: bash scripts/ci/gitee-job.sh <fmt|mod|lint|test|integration|vuln|arch|secrets|openapi|openapi-docs|build|deploy|frontend>
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

MODULE="${MODULE:-github.com/admin-frame/admin-frame}"
GOLANGCI_LINT_VERSION="${GOLANGCI_LINT_VERSION:-v2.14.0}"
GOIMPORTS_VERSION="${GOIMPORTS_VERSION:-v0.30.0}"
GOVULNCHECK_VERSION="${GOVULNCHECK_VERSION:-v1.1.4}"

export GOPROXY="${GOPROXY:-https://goproxy.cn,direct}"
export GOSUMDB="${GOSUMDB:-sum.golang.google.cn}"
if command -v go >/dev/null 2>&1; then
  export PATH="$(go env GOPATH)/bin:${PATH}"
fi

job="${1:-}"
if [[ -z "${job}" ]]; then
  echo "usage: $0 <fmt|mod|lint|test|integration|vuln|arch|secrets|openapi|openapi-docs|build|deploy|frontend>" >&2
  exit 2
fi

if command -v go >/dev/null 2>&1; then
  echo "==> go version: $(go version)"
fi
echo "==> job: ${job}"

case "${job}" in
  fmt)
    # 与 Makefile GO_DIRS 对齐：只扫源码树，避开 CI 工作区内的工具链目录
    # （如 GitLab 的 .ci-tools/go，否则会扫到 Go 发行版自带的 test/*.go）。
    go_dirs=(./cmd ./internal ./pkg ./scripts ./tests)
    out="$(gofmt -l "${go_dirs[@]}")"
    if [[ -n "${out}" ]]; then
      echo "gofmt needed on:" >&2
      echo "${out}" >&2
      exit 1
    fi
    go install "golang.org/x/tools/cmd/goimports@${GOIMPORTS_VERSION}"
    out="$(goimports -local "${MODULE}" -l "${go_dirs[@]}")"
    if [[ -n "${out}" ]]; then
      echo "goimports needed on:" >&2
      echo "${out}" >&2
      exit 1
    fi
    ;;
  mod)
    # 与 Makefile tidy-check 一致：要求 tidy 幂等（CI 干净检出 + 已提交 go.mod 时等价于 git diff 干净）
    tmp="$(mktemp -d)"
    cp go.mod "${tmp}/"
    if [[ -f go.sum ]]; then cp go.sum "${tmp}/"; fi
    go mod tidy
    if ! cmp -s "${tmp}/go.mod" go.mod || { [[ -f go.sum ]] && ! cmp -s "${tmp}/go.sum" go.sum; }; then
      echo "error: go mod tidy changed go.mod/go.sum; commit the result" >&2
      diff -u "${tmp}/go.mod" go.mod || true
      rm -rf "${tmp}"
      exit 1
    fi
    rm -rf "${tmp}"
    ;;
  lint)
    # 走 GOPROXY 安装，避免自建 runner 直连 GitHub install.sh / releases 失败。
    go install "github.com/golangci/golangci-lint/v2/cmd/golangci-lint@${GOLANGCI_LINT_VERSION}"
    golangci-lint run ./...
    ;;
  test)
    # 与本地 / GitHub 判定等价：IAM 覆盖率门禁要求真实 MySQL，禁止空 DSN 静默跳过。
    if [[ -z "${IAM_TEST_MYSQL_DSN:-}" ]]; then
      echo "ERROR: IAM_TEST_MYSQL_DSN is required for test job (P1-5 / CI-17)" >&2
      echo "      GitLab 请声明 services.mysql 或配置变量；Gitee/Gitea 须在控制台配置同名变量。" >&2
      exit 1
    fi
    if [[ -z "${GIT_BASE_REF:-}" ]]; then
      if [[ -n "${CI_MERGE_REQUEST_DIFF_BASE_SHA:-}" ]]; then
        export GIT_BASE_REF="${CI_MERGE_REQUEST_DIFF_BASE_SHA}"
        echo "==> GIT_BASE_REF defaulted to MR base ${GIT_BASE_REF}"
      else
        # GitLab/Gitea 功能分支克隆常不含默认分支：先拉取再解析。
        default_branch="${CI_DEFAULT_BRANCH:-main}"
        if command -v git >/dev/null 2>&1; then
          git fetch --no-tags --depth=1 origin "${default_branch}" 2>/dev/null || true
          git fetch --no-tags --depth=1 origin main master 2>/dev/null || true
        fi
        for candidate in \
          "origin/${default_branch}" \
          origin/main origin/master \
          gitlab/main gitea/main \
          main master; do
          if git rev-parse --verify --quiet "${candidate}^{commit}" >/dev/null; then
            export GIT_BASE_REF="${candidate}"
            echo "==> GIT_BASE_REF defaulted to ${GIT_BASE_REF}"
            break
          fi
        done
        # 仍无主干时：push 流水线用上一提交作差量基线（新建分支首次推送除外）。
        zero_sha="0000000000000000000000000000000000000000"
        if [[ -z "${GIT_BASE_REF:-}" \
          && -n "${CI_COMMIT_BEFORE_SHA:-}" \
          && "${CI_COMMIT_BEFORE_SHA}" != "${zero_sha}" ]]; then
          export GIT_BASE_REF="${CI_COMMIT_BEFORE_SHA}"
          echo "==> GIT_BASE_REF defaulted to push before SHA ${GIT_BASE_REF}"
        fi
      fi
    fi
    bash scripts/ci/run-tests.sh
    ;;
  integration)
    bash scripts/ci/run-integration-tests.sh
    ;;
  vuln)
    # 与 GitHub ci.yml 对齐：走 check-vuln.sh（含 allowlist 口径），再跑依赖规范。
    bash scripts/ci/check-vuln.sh
    bash scripts/ci/check-deps.sh
    ;;
  arch)
    bash scripts/ci/check-transport-imports.sh
    bash scripts/ci/check-layering.sh
    bash scripts/ci/check-ci-paths.sh
    bash scripts/ci/check-ci-parity.sh
    bash scripts/ci/check-migrations.sh
    bash scripts/ci/check-reliability.sh
    bash scripts/ci/check-observability.sh
    bash scripts/ci/check-git.sh
    bash scripts/ci/check-release.sh
    bash scripts/ci/check-sbom.sh
    bash scripts/ci/check-runbooks.sh
    bash scripts/ci/check-oncall.sh
    bash scripts/ci/check-audit.sh
    bash scripts/ci/check-license.sh
    bash scripts/ci/check-codegen.sh
    bash scripts/ci/check-perf.sh
    bash scripts/ci/check-idempotency.sh
    bash scripts/ci/check-outbox.sh
    bash scripts/ci/check-authn.sh
    bash scripts/ci/check-alerts.sh
    bash scripts/ci/check-backup.sh
    ;;
  secrets)
    bash scripts/ci/check-debug-endpoints.sh
    bash scripts/ci/gitleaks.sh
    bash scripts/ci/check-no-static-config.sh
    ;;
  openapi)
    bash scripts/ci/check-openapi.sh
    ;;
  openapi-docs)
    make openapi-artifacts
    ;;
  build)
    mkdir -p bin
    go build -ldflags "-s -w" -o bin/admin-api ./cmd/admin-api
    go build -ldflags "-s -w" -o bin/biz-api ./cmd/biz-api
    go build -ldflags "-s -w" -o bin/c-api ./cmd/c-api
    go build -ldflags "-s -w" -o bin/worker ./cmd/worker
    go build -ldflags "-s -w" -o bin/robot-tunnel ./cmd/robot-tunnel
    go build -ldflags "-s -w" -o bin/migrate ./cmd/migrate
    ;;
  deploy)
    bash scripts/ci/check-deploy.sh
    bash scripts/ci/check-alerts.sh
    # check-release 的金丝雀渲染断言需要 helm；无 helm 时该段 SKIP。
    bash scripts/ci/check-release.sh
    ;;
  frontend)
    bash scripts/ci/frontend-check.sh
    ;;
  *)
    echo "unknown job: ${job}" >&2
    exit 2
    ;;
esac

echo "OK: ${job}"
