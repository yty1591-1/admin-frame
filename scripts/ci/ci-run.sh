#!/usr/bin/env bash
# 跑指定 make 目标并汇总「本次到底跳过了什么」。
#
# 动机：门禁脚本在缺前置条件时会 SKIP 而不是 FAIL（本地无 MySQL/无 helm/无 CGO 时便于
# 只跑其余检查）。代价是跳过信息淹没在几百行日志里，最终只看得到 MAKE_EXIT=0。
# 2026-11-07 的 `internal/iam total 68.5% < 69%` 就是被这层降级藏住的。
#
# 行为：
#   1. 执行 make，输出同时落盘（默认 tmp/ci/ci-<时间戳>.log）；
#   2. 汇总所有 SKIP/跳过行与「DSN 为空」类静默跳过；
#   3. 默认 CI_STRICT=1：任何跳过即失败（与远端 Gitea/GitHub 判定等价，CI-17）。
#      仅调试门禁脚本时可显式 CI_STRICT=0。
#
# 用法:
#   bash scripts/ci/ci-run.sh              # 等价 make ci-gates + 严格汇总
#   bash scripts/ci/ci-run.sh ci-gates
#   CI_STRICT=0 bash scripts/ci/ci-run.sh  # 仅汇总、不因跳过失败（调试用）
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

# 与 scripts/ci/gitee-job.sh 一致：Go 安装的工具（golangci-lint / govulncheck /
# goimports / gosec）落在 $(go env GOPATH)/bin，而 WSL 与 Git Bash 默认不把该目录
# 放进 PATH，`make ci` 会以 `golangci-lint: No such file or directory` 失败——
# 这是环境缺失，不是门禁结论。这里补齐后再执行，缺工具仍会硬失败（不豁免）。
if command -v go >/dev/null 2>&1; then
  go_bin="$(go env GOPATH 2>/dev/null || true)/bin"
  if [[ -n "${go_bin}" && -d "${go_bin}" ]]; then
    case ":${PATH}:" in
      *":${go_bin}:"*) ;;
      *) export PATH="${go_bin}:${PATH}" ;;
    esac
  fi
fi

LOG_DIR="${CI_LOG_DIR:-tmp/ci}"
mkdir -p "${LOG_DIR}"
log="${LOG_DIR}/ci-$(date +%Y%m%d-%H%M%S).log"

targets=("$@")
if [[ "${#targets[@]}" -eq 0 ]]; then
  targets=(ci-gates)
fi

# 本地与远端判定等价：不再维护「允许跳过」白名单。
# 缺 MySQL / 缺 CGO / 缺 promtool 等必须先补齐依赖（make ci-full），不得靠豁免变绿。
ALLOW=()

# 与远端 CI 一致：独立门禁目标默认并发执行（对齐 workflow 多 job 并行）。
# CI_PARALLEL=1 可强制串行排障；未设置时取 NUMBER_OF_PROCESSORS / nproc，上限 8。
if [[ -z "${CI_PARALLEL:-}" ]]; then
  CI_PARALLEL="${NUMBER_OF_PROCESSORS:-}"
fi
if [[ -z "${CI_PARALLEL}" ]]; then
  CI_PARALLEL="$(nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || echo 4)"
fi
if [[ "${CI_PARALLEL}" -gt 8 ]]; then
  CI_PARALLEL=8
fi
if [[ "${CI_PARALLEL}" -lt 1 ]]; then
  CI_PARALLEL=1
fi

echo "==> make -j${CI_PARALLEL} ${targets[*]}（日志: ${log}）"
set +e
make -j"${CI_PARALLEL}" "${targets[@]}" 2>&1 | tee "${log}"
status=${PIPESTATUS[0]}
set -e

# 「静默消失」的门禁不会打印 SKIP，只能从环境反推：DSN 为空时
# check-iam-coverage.sh 以前会直接不跑 total 与 persistence。
# 只在整套门禁（ci / ci-gates / test-ci）时判定。
env_skips=()
if printf '%s\n' "${targets[@]}" | grep -qxE 'ci|ci-gates|test-ci'; then
  for v in IAM_TEST_MYSQL_DSN TENANT_TEST_MYSQL_DSN NOTIFY_TEST_MYSQL_DSN FEATUREFLAG_TEST_MYSQL_DSN; do
    if [[ -z "${!v:-}" ]]; then
      env_skips+=("${v} empty: 依赖真实 MySQL 的用例与 IAM 总体覆盖率门禁未生效")
    fi
  done
fi

mapfile -t skip_lines < <(grep -nE 'SKIP:|skipped|跳过' "${log}" 2>/dev/null \
  | grep -vE '^[0-9]+:[[:space:]]*#' \
  | grep -vE '^[0-9]+:OK:' || true)
# 排除 `OK: ... skipped ...`：那是门禁自己的通过结论（如「本次未改动 IAM 生产代码，
# 无需 diff 覆盖率」），不是缺口。真正的缺口不会以 OK 开头。

allowed=()
blocked=()
for line in "${skip_lines[@]}"; do
  body="${line#*:}"
  matched=0
  for rule in "${ALLOW[@]}"; do
    pattern="${rule%%|*}"
    reason="${rule#*|}"
    if grep -qE -- "${pattern}" <<< "${body}"; then
      allowed+=("${reason}  ← ${body}")
      matched=1
      break
    fi
  done
  [[ "${matched}" -eq 1 ]] || blocked+=("${body}")
done

echo
echo "==> 跳过项汇总"
if [[ "${#allowed[@]}" -eq 0 && "${#blocked[@]}" -eq 0 && "${#env_skips[@]}" -eq 0 ]]; then
  echo "    无：本次运行与远端 CI 判定等价"
else
  if [[ "${#allowed[@]}" -gt 0 ]]; then
    echo "    已豁免（${#allowed[@]}）:"
    for a in "${allowed[@]}"; do echo "      - ${a}"; done
  fi
  if [[ "${#env_skips[@]}" -gt 0 ]]; then
    echo "    环境缺失导致的静默跳过（${#env_skips[@]}）:"
    for e in "${env_skips[@]}"; do echo "      - ${e}"; done
  fi
  if [[ "${#blocked[@]}" -gt 0 ]]; then
    echo "    未豁免（${#blocked[@]}）:"
    for b in "${blocked[@]}"; do echo "      - ${b}"; done
  fi
fi
echo

if [[ "${status}" -ne 0 ]]; then
  echo "FAIL: make ${targets[*]} exit ${status}（详见 ${log}）" >&2
  exit "${status}"
fi

# 默认严格：任何跳过都失败。CI_STRICT=0 仅供调试门禁脚本。
if [[ "${CI_STRICT:-1}" == "1" ]]; then
  unaccounted=$(( ${#blocked[@]} + ${#env_skips[@]} + ${#allowed[@]} ))
  if [[ "${unaccounted}" -gt 0 ]]; then
    echo "STRICT FAIL: ${unaccounted} 项门禁未执行（远端 CI 会执行或要求同等依赖）。" >&2
    echo "  用 make ci-full 补齐 MySQL/Redis/RustFS 与 -race，或导出 IAM_TEST_MYSQL_DSN 等环境变量。" >&2
    exit 1
  fi
  echo "OK: strict（无跳过）"
fi

echo "OK: ${targets[*]}"
