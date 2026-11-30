#!/bin/sh
# 本地 compose：驱动安装向导 begin → apply → complete（ADR-0018）。
# 由 install-runner 服务调用；已 ready 时为空操作。
set -eu

API_URL="${CONFIG_API_URL:-http://config-api:8085}"
TOKEN="${CONFIG_INSTALL_SETUP_TOKEN:?CONFIG_INSTALL_SETUP_TOKEN is required}"
OWNER="${CONFIG_INSTALL_OWNER:-local-dev}"
TIMEOUT="${INSTALL_WAIT_SECONDS:-120}"

wait_readyz() {
  i=0
  while [ "$i" -lt "$TIMEOUT" ]; do
    if curl -fsS -o /dev/null --max-time 2 "${API_URL}/readyz"; then
      return 0
    fi
    i=$((i + 1))
    sleep 1
  done
  echo "ERROR: config-api /readyz timeout (${TIMEOUT}s)" >&2
  return 1
}

install_status() {
  curl -fsS --max-time 5 "${API_URL}/internal/v1/install/status" 2>/dev/null || true
}

field() {
  # 极简 JSON 字段抽取（status/owner）；无 jq 依赖。
  printf '%s' "$1" | tr -d '\r' | sed -n "s/.*\"$2\":\"\\([^\"]*\\)\".*/\\1/p" | head -n 1
}

post() {
  path="$1"
  body="$2"
  code="$(curl -sS -o /tmp/install-body -w '%{http_code}' -X POST "${API_URL}/internal/v1/install/${path}" \
    -H 'Content-Type: application/json' \
    -H "X-Config-Install-Token: ${TOKEN}" \
    -d "${body}" || true)"
  cat /tmp/install-body 2>/dev/null || true
  echo
  case "$code" in
    2*) return 0 ;;
    *)
      echo "ERROR: install ${path} HTTP ${code}" >&2
      return 1
      ;;
  esac
}

echo "waiting for config-api ${API_URL}/readyz ..."
wait_readyz

status_body="$(install_status)"
status="$(field "$status_body" status)"
if [ "$status" = "ready" ]; then
  echo "install already ready; skip"
  exit 0
fi

owner="$(field "$status_body" owner)"
if [ -n "$owner" ]; then
  OWNER="$owner"
fi

# 本地联调必需覆盖：mysql + redis（identity 撤销）+ jwt（identity.enabled）。
# storage 保持 memory，避免未起 RustFS 时阻塞 complete。
if [ -n "${CONFIG_INSTALL_APPLY_BODY:-}" ]; then
  apply_body="${CONFIG_INSTALL_APPLY_BODY}"
else
  apply_body="{\"owner\":\"${OWNER}\",\"overrides\":{\"db.driver\":\"mysql\",\"storage.driver\":\"memory\",\"auth.mode\":\"jwt\",\"redis.addr\":\"redis:6379\",\"idempotency.driver\":\"redis\",\"rate_limit.driver\":\"redis\"}}"
fi

echo "install: begin → apply → complete (owner=${OWNER}, status=${status:-none})"
post begin "{\"owner\":\"${OWNER}\"}"
post apply "${apply_body}"
post complete "{\"owner\":\"${OWNER}\"}"

status_body="$(install_status)"
status="$(field "$status_body" status)"
if [ "$status" != "ready" ]; then
  echo "ERROR: install status=${status:-unknown} after complete" >&2
  echo "$status_body" >&2
  exit 1
fi
echo "install complete (status=ready)"
