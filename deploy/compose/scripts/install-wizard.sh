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
#
# robotgateway.tunnel.enabled=true 也在这一步播种：隧道进程对这个键是硬门禁
# （未开直接退出启动），而改值要走「配置项 → 发布版本」完整链路、需要管理员
# 令牌。本地开发没必要为此先登录一次，安装期把它作为 dev 默认值写进去最省事。
# 不开 --profile tunnel 时该键不影响其它四进程。
# 机器人令牌签名私钥：spec 里 AutoGenerate=false、dev 又不属 prod-like，
# 所以 EnsureAutoSecrets 永远不会播种它。缺了 biz-api 会跳过 /biz/v1/robots/token
# 并在 /readyz 报 degraded。本地由 gen-dev-tunnel-certs.sh 生成一份，
# 这里以明文覆盖写进密钥子域（与其它 overrides 同一事务内完成）。
SIGNING_KEY_FILE="${ROBOT_SIGNING_KEY_FILE:-/certs/signing-private-key.pem}"
signing_override=""
if [ -f "$SIGNING_KEY_FILE" ]; then
  # PEM 只含 base64 字符与分隔行，把换行转成 \n 即可安全嵌入 JSON 字符串。
  signing_escaped="$(awk '{printf "%s\\n", $0}' "$SIGNING_KEY_FILE")"
  signing_override=",\"robotgateway.signing.private_key\":\"${signing_escaped}\""
fi

if [ -n "${CONFIG_INSTALL_APPLY_BODY:-}" ]; then
  apply_body="${CONFIG_INSTALL_APPLY_BODY}"
else
  apply_body="{\"owner\":\"${OWNER}\",\"overrides\":{\"db.driver\":\"mysql\",\"storage.driver\":\"memory\",\"auth.mode\":\"jwt\",\"redis.addr\":\"redis:6379\",\"idempotency.driver\":\"redis\",\"rate_limit.driver\":\"redis\",\"robotgateway.tunnel.enabled\":\"true\"${signing_override}}}"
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
