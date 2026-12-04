#!/usr/bin/env bash
# CI / make test-ci：全量测试（优先 -race）+ TESTING_STANDARDS 门禁。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

if ! command -v go >/dev/null 2>&1; then
  for d in "/c/Program Files/Go/bin" "/usr/local/go/bin" "${HOME}/go/bin"; do
    if [[ -x "${d}/go" || -x "${d}/go.exe" ]]; then
      export PATH="${d}:${PATH}"
      break
    fi
  done
fi

race_ok=0
if [[ "$(go env CGO_ENABLED)" == "1" ]] && { command -v gcc >/dev/null 2>&1 || command -v clang >/dev/null 2>&1; }; then
  race_ok=1
fi

# Windows 宿主上的 -race 二进制在并发门禁负载下会稳定以 0xc0000139
# （STATUS_ENTRYPOINT_NOT_FOUND）闪退，与被测代码无关。本地等价竞态检测走
# scripts/ci/run-race-tests.sh（Linux 容器，ci-full 步骤 4）。
if [[ "$(go env GOOS)" == "windows" && "${race_ok}" -eq 1 ]]; then
  echo "WARN: host -race disabled on windows (0xc0000139 under load); ci-full/ci-race covers it in Linux" >&2
  race_ok=0
fi

# 集成包共用同一套 MySQL（CI service / 本地 compose），包级并行会互相 reset 清表、
# 争抢固定 bootstrap 账号（2026-11-07 假红）。run-integration-tests.sh 早已 -p 1。
# Linux/macOS：非集成包默认并发；集成包 -p 1。Windows：整树 -p 1，降低文件锁争用。
UNIT_PATTERNS=(./cmd/... ./internal/... ./pkg/... ./scripts/... ./tests/contract/... ./tests/e2e/...)
INT_PATTERN=./tests/integration/...

merge_coverprofiles() {
  local out="$1"
  shift
  local first=1 f
  : >"${out}.tmp"
  for f in "$@"; do
    [[ -s "${f}" ]] || continue
    if [[ "${first}" -eq 1 ]]; then
      cat "${f}" >"${out}.tmp"
      first=0
    else
      tail -n +2 "${f}" >>"${out}.tmp"
    fi
  done
  if [[ ! -s "${out}.tmp" ]]; then
    rm -f "${out}.tmp"
    return 0
  fi
  mv "${out}.tmp" "${out}"
}

rm -f coverage.unit.out coverage.int.out coverage.out

if [[ "${race_ok}" -ne 1 && "$(go env GOOS)" != "windows" ]]; then
  echo "error: -race required but CGO toolchain unavailable (TEST-04)" >&2
  exit 1
fi
if [[ "${race_ok}" -ne 1 ]]; then
  echo "WARN: running without -race on this host (GitHub/Gitee Linux CI still uses -race)" >&2
fi

race_flag=()
if [[ "${race_ok}" -eq 1 ]]; then
  race_flag=(-race)
fi

if [[ "$(go env GOOS)" == "windows" ]]; then
  echo "==> go test ${race_flag[*]:-} -p 1 -count=1 -coverprofile=coverage.out ./... (windows: serial packages)"
  go test "${race_flag[@]}" -p 1 -count=1 -coverprofile=coverage.out ./...
else
  echo "==> go test ${race_flag[*]:-} -count=1 -coverprofile=coverage.unit.out ${UNIT_PATTERNS[*]}"
  go test "${race_flag[@]}" -count=1 -coverprofile=coverage.unit.out "${UNIT_PATTERNS[@]}"
  echo "==> go test ${race_flag[*]:-} -p 1 -count=1 -coverprofile=coverage.int.out ${INT_PATTERN}"
  go test "${race_flag[@]}" -p 1 -count=1 -coverprofile=coverage.int.out "${INT_PATTERN}"
  merge_coverprofiles coverage.out coverage.unit.out coverage.int.out
  rm -f coverage.unit.out coverage.int.out
fi

bash scripts/ci/check-test-gates.sh
