#!/usr/bin/env bash
# 安装 Bootstrap 联调（IB-07）。
# 默认离线：跑 InstallService 端到端单测并写出 JSON 产物；不启服务、不碰设备、不访问外仓。
# live：须显式 --execute，且当前仅登记「真机待补」——本仓无 Bootstrap 二进制，不能假装跑通裸机下载。
#
# 用法：
#   bash scripts/ops/robot-install-bootstrap-drill.sh --offline
#   bash scripts/ops/robot-install-bootstrap-drill.sh --offline --json \
#     --artifact docs/incident/drills/artifacts/2026-12-04-install-bootstrap.json
#   bash scripts/ops/robot-install-bootstrap-drill.sh --live --execute   # 明确拒绝并提示缺口
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

MODE=offline
EXECUTE=false
JSON=0
ARTIFACT=""

usage() {
  sed -n '2,12p' "$0" | sed 's/^# \{0,1\}//'
}

fail() { printf '错误：%s\n' "$*" >&2; exit 2; }

while (($#)); do
  case "$1" in
    --offline) MODE=offline; shift ;;
    --live) MODE=live; shift ;;
    --execute) EXECUTE=true; shift ;;
    --json) JSON=1; shift ;;
    --artifact)
      (($# >= 2)) && [[ -n "$2" && "$2" != --* ]] || fail "--artifact 缺少路径"
      ARTIFACT=$2
      shift 2
      ;;
    --help|-h) usage; exit 0 ;;
    *) fail "未知参数 $1" ;;
  esac
done

now_iso() { date -u +"%Y-%m-%dT%H:%M:%SZ"; }
now_ms() {
  if command -v python3 >/dev/null 2>&1; then
    python3 -c 'import time; print(int(time.time()*1000))'
  else
    # 无 python 时退化为秒级精度，仅用于 elapsed 粗估
    echo $(($(date +%s) * 1000))
  fi
}

write_artifact() {
  local verdict=$1 elapsed=$2 detail=$3
  [[ -n "$ARTIFACT" ]] || return 0
  mkdir -p "$(dirname "$ARTIFACT")"
  cat >"$ARTIFACT" <<EOF
{
  "generated_by": "scripts/ops/robot-install-bootstrap-drill.sh",
  "mode": "${MODE}",
  "generated_at": "$(now_iso)",
  "verdict": "${verdict}",
  "elapsed_ms": ${elapsed},
  "checks": [
    {
      "check": "install_bootstrap_drill_test",
      "status": "$([[ "$verdict" == PASS ]] && echo pass || echo fail)",
      "detail": $(printf '%s' "$detail" | python3 -c 'import json,sys; print(json.dumps(sys.stdin.read().strip()))' 2>/dev/null || printf '"%s"' "$detail")
    }
  ],
  "coverage": {
    "platform_path": "issue→bootstrap→manifest(mirror)→progress→version_gate→redeem→install-status→tunnel_auth",
    "bare_metal_download": "not_covered",
    "tunnel_hello_live": "not_covered"
  }
}
EOF
  printf '产物已写入：%s\n' "$ARTIFACT"
}

if [[ "$MODE" == live ]]; then
  [[ "$EXECUTE" == true ]] || fail "live 必须同时指定 --execute"
  cat <<'MSG' >&2
错误：IB-07 live 真机路径尚未可自动执行。
原因：Bootstrap Installer / ros_gateway 二进制在外仓；本仓仅提供平台侧契约与 InstallService。
补做：在具备外仓制品与测试设备时，按 docs/incident/drills/2026-12-04-install-bootstrap.md「未覆盖」执行并回填证据。
MSG
  exit 2
fi

[[ "$EXECUTE" == false ]] || fail "离线模式不接受 --execute"

resolve_go() {
  if [[ -n "${GO_BIN:-}" && -x "${GO_BIN}" ]]; then
    printf '%s\n' "${GO_BIN}"
    return 0
  fi
  local candidate
  for candidate in go go.exe \
    "/mnt/c/Program Files/Go/bin/go.exe" \
    "/c/Program Files/Go/bin/go.exe" \
    "/Program Files/Go/bin/go.exe"; do
    if command -v "$candidate" >/dev/null 2>&1; then
      command -v "$candidate"
      return 0
    fi
    if [[ -x "$candidate" ]]; then
      printf '%s\n' "$candidate"
      return 0
    fi
  done
  return 1
}

GO_CMD="$(resolve_go)" || fail "离线联调需要 go（可设 GO_BIN 指向 go 可执行文件）"

STARTED="$(now_ms)"
LOG="$(mktemp)"
trap 'rm -f "$LOG"' EXIT

set +e
"$GO_CMD" test ./internal/robotgateway/app -count=1 -run 'TestInstallBootstrapDrillPath|TestInstallManifestExternalAndMirror|TestInstallRedeemVersionGate|TestInstallProgressAndStatus' >"$LOG" 2>&1
RC=$?
set -e
ELAPSED=$(( $(now_ms) - STARTED ))

if [[ $RC -ne 0 ]]; then
  cat "$LOG" >&2
  DETAIL="go test failed (exit ${RC})"
  [[ $JSON -eq 1 || -n $ARTIFACT ]] && write_artifact FAIL "$ELAPSED" "$DETAIL"
  fail "离线联调失败：见上方 go test 输出"
fi

printf '离线联调通过：InstallService 主路径（bootstrap→manifest→progress→redeem→tunnel_auth）。\n'
printf '真机下载 / tunnel_hello 实连：未覆盖（见演练记录「未覆盖」）。\n'
DETAIL="go test PASS; packages=internal/robotgateway/app; tests=TestInstallBootstrapDrillPath(+gates)"
if [[ $JSON -eq 1 && -z $ARTIFACT ]]; then
  ARTIFACT="docs/incident/drills/artifacts/install-bootstrap-offline.json"
fi
write_artifact PASS "$ELAPSED" "$DETAIL"
exit 0
