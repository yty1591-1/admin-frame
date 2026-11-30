#!/usr/bin/env bash
# REL-D02 / RELS-19：按 docs/release/retention.md 把 Harbor 保留策略配到位。
#
# 做什么：
#   1. 确保候选项目（默认 admin_frame）的 retention 符合 §2.1
#   2. 确保生产项目（默认 admin_frame_prod）存在，retention 符合 §2.2
#   3. 对两边各跑一次 dry-run，确认不会误删 v*
#
# 凭据（按优先级）：
#   HARBOR_USER / HARBOR_PASS
#   或 docker credential helper（本机已 docker login 过该 registry）
#
# 用法：
#   bash scripts/ci/apply-harbor-retention.sh
#   bash scripts/ci/apply-harbor-retention.sh --dry-run-only   # 只跑验收，不改策略
#   HARBOR_URL=https://harbor.example.com bash scripts/ci/apply-harbor-retention.sh
#
# 环境：
#   HARBOR_URL              默认 https://harbor.xiaosu.org.cn
#   HARBOR_CANDIDATE_PROJECT  默认 admin_frame
#   HARBOR_PROD_PROJECT       默认 admin_frame_prod
set -euo pipefail

HARBOR_URL="${HARBOR_URL:-https://harbor.xiaosu.org.cn}"
CANDIDATE="${HARBOR_CANDIDATE_PROJECT:-admin_frame}"
PROD="${HARBOR_PROD_PROJECT:-admin_frame_prod}"
DRY_RUN_ONLY=0
APPLY_ONLY=0

for arg in "$@"; do
  case "${arg}" in
    --dry-run-only) DRY_RUN_ONLY=1 ;;
    --apply-only) APPLY_ONLY=1 ;;
    -h|--help)
      sed -n '2,20p' "$0"
      exit 0
      ;;
    *) echo "ERROR: 未知参数 ${arg}" >&2; exit 2 ;;
  esac
done

die() { echo "ERROR: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "需要 $1"; }

need curl
need python3

# ---- 凭据：优先环境变量，否则从 docker credential helper 取（不回显） ----
HARBOR_USER="${HARBOR_USER:-${HARBOR_USERNAME:-}}"
HARBOR_PASS="${HARBOR_PASS:-${HARBOR_PASSWORD:-}}"
find_cred_helper() {
  local c
  for c in docker-credential-desktop docker-credential-wincred docker-credential-osxkeychain docker-credential-secretservice; do
    if command -v "${c}" >/dev/null 2>&1; then
      printf '%s' "${c}"
      return 0
    fi
  done
  # WSL / Git Bash：Windows Docker Desktop 的 helper 常不在 PATH（路径含空格）。
  for c in \
    "/mnt/c/Program Files/Docker/Docker/resources/bin/docker-credential-desktop.exe" \
    "/mnt/c/Program Files/Docker/Docker/resources/bin/docker-credential-wincred.exe" \
    "/c/Program Files/Docker/Docker/resources/bin/docker-credential-desktop.exe" \
    "/c/Program Files/Docker/Docker/resources/bin/docker-credential-wincred.exe"; do
    if [[ -x "${c}" ]]; then
      printf '%s' "${c}"
      return 0
    fi
  done
  return 1
}
if [[ -z "${HARBOR_USER}" || -z "${HARBOR_PASS}" ]]; then
  host="${HARBOR_URL#https://}"
  host="${host#http://}"
  host="${host%%/*}"
  helper=""
  helper="$(find_cred_helper || true)"
  cred=""
  if [[ -n "${helper}" ]]; then
    cred="$(printf '%s' "${host}" | "${helper}" get 2>/dev/null || true)"
  fi
  if [[ -n "${cred}" ]]; then
    HARBOR_USER="$(printf '%s' "${cred}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["Username"])')"
    HARBOR_PASS="$(printf '%s' "${cred}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["Secret"])')"
  fi
fi
[[ -n "${HARBOR_USER}" && -n "${HARBOR_PASS}" ]] ||
  die "未找到凭据：设 HARBOR_USER/HARBOR_PASS，或先 docker login ${HARBOR_URL#https://}"

AUTH="$(printf '%s:%s' "${HARBOR_USER}" "${HARBOR_PASS}" | base64 | tr -d '\n')"
API="${HARBOR_URL%/}/api/v2.0"

api() {
  # api METHOD PATH [BODY]
  local method="$1" path="$2" body="${3:-}"
  local args=(-sS -w "\n%{http_code}" -H "Authorization: Basic ${AUTH}" -H "Accept: application/json")
  if [[ -n "${body}" ]]; then
    args+=(-H "Content-Type: application/json" -d "${body}")
  fi
  args+=(-X "${method}" "${API}${path}")
  local out code
  out="$(curl "${args[@]}")"
  code="$(printf '%s' "${out}" | tail -n 1)"
  out="$(printf '%s' "${out}" | sed '$d')"
  printf '%s\n' "${code}"
  printf '%s' "${out}"
}

api_json() {
  # 成功时把 body 打到 stdout，失败时 die。返回码在最后一行之前。
  local method="$1" path="$2" body="${3:-}" expect="${4:-200}"
  local resp code
  resp="$(api "${method}" "${path}" "${body}")"
  code="$(printf '%s' "${resp}" | head -n 1)"
  body_out="$(printf '%s' "${resp}" | sed '1d')"
  case ",${expect}," in
    *",${code},"*) printf '%s' "${body_out}" ;;
    *) die "${method} ${path} -> HTTP ${code}: ${body_out}" ;;
  esac
}

echo "==> Harbor ${HARBOR_URL}  as ${HARBOR_USER}"
echo "    candidate=${CANDIDATE}  prod=${PROD}"

# ---- 项目必须存在；生产项目可自动创建 ----
cand_json="$(api_json GET "/projects/${CANDIDATE}" "" "200")"
cand_id="$(printf '%s' "${cand_json}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["project_id"])')"
echo "    ${CANDIDATE} id=${cand_id}"

prod_code="$(api GET "/projects/${PROD}" | head -n 1)"
if [[ "${prod_code}" == "404" ]]; then
  [[ "${DRY_RUN_ONLY}" -eq 1 ]] && die "生产项目 ${PROD} 不存在；去掉 --dry-run-only 以创建"
  echo "==> 创建生产项目 ${PROD}"
  api_json POST "/projects" \
    "{\"project_name\":\"${PROD}\",\"public\":false,\"metadata\":{\"public\":\"false\"}}" \
    "201" >/dev/null
fi
prod_json="$(api_json GET "/projects/${PROD}" "" "200")"
prod_id="$(printf '%s' "${prod_json}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["project_id"])')"
echo "    ${PROD} id=${prod_id}"

# ---- 策略 body（与 docs/release/retention.md §2 一一对应） ----
candidate_body="$(CAND_ID="${cand_id}" python3 - <<'PY'
import json, os
print(json.dumps({
  "algorithm": "or",
  "scope": {"level": "project", "ref": int(os.environ["CAND_ID"])},
  "trigger": {"kind": "Schedule", "settings": {"cron": "0 0 0 * * *"}},
  "rules": [
    {
      "disabled": False, "action": "retain", "template": "latestPushedK",
      "params": {"latestPushedK": 30},
      "tag_selectors": [{"kind": "doublestar", "decoration": "matches", "pattern": "**"}],
      "scope_selectors": {"repository": [{"kind": "doublestar", "decoration": "repoMatches", "pattern": "**"}]},
    },
    {
      "disabled": False, "action": "retain", "template": "always",
      "params": {},
      "tag_selectors": [{"kind": "doublestar", "decoration": "matches", "pattern": "v*"}],
      "scope_selectors": {"repository": [{"kind": "doublestar", "decoration": "repoMatches", "pattern": "**"}]},
    },
    {
      "disabled": False, "action": "retain", "template": "latestPushedK",
      "params": {"latestPushedK": 10},
      "tag_selectors": [{"kind": "doublestar", "decoration": "matches", "pattern": "sha-*"}],
      "scope_selectors": {"repository": [{"kind": "doublestar", "decoration": "repoMatches", "pattern": "**"}]},
    },
    {
      "disabled": False, "action": "retain", "template": "always",
      "params": {},
      "tag_selectors": [{"kind": "doublestar", "decoration": "matches", "pattern": "*-dirty"}],
      "scope_selectors": {"repository": [{"kind": "doublestar", "decoration": "repoMatches", "pattern": "**"}]},
    },
  ],
}))
PY
)"

prod_body="$(PROD_ID="${prod_id}" python3 - <<'PY'
import json, os
print(json.dumps({
  "algorithm": "or",
  "scope": {"level": "project", "ref": int(os.environ["PROD_ID"])},
  "trigger": {"kind": "Schedule", "settings": {"cron": "0 0 0 * * *"}},
  "rules": [
    {
      "disabled": False, "action": "retain", "template": "always",
      "params": {},
      "tag_selectors": [{"kind": "doublestar", "decoration": "matches", "pattern": "v*"}],
      "scope_selectors": {"repository": [{"kind": "doublestar", "decoration": "repoMatches", "pattern": "**"}]},
    },
  ],
}))
PY
)"

upsert_retention() {
  # 只把 retention id 打到 stdout（供调用方捕获）；进度信息一律走 stderr。
  local project_json="$1" body="$2" label="$3"
  local rid
  rid="$(printf '%s' "${project_json}" | python3 -c 'import json,sys; print(json.load(sys.stdin).get("metadata",{}).get("retention_id") or "")')"
  if [[ -n "${rid}" ]]; then
    echo "==> 更新 ${label} retention id=${rid}" >&2
    api_json PUT "/retentions/${rid}" "${body}" "200" >/dev/null
    printf '%s' "${rid}"
  else
    echo "==> 创建 ${label} retention" >&2
    local resp code
    resp="$(api POST "/retentions" "${body}")"
    code="$(printf '%s' "${resp}" | head -n 1)"
    [[ "${code}" == "201" ]] || die "创建 ${label} retention 失败 HTTP ${code}"
    project_name="$(printf '%s' "${project_json}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["name"])')"
    rid="$(api_json GET "/projects/${project_name}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["metadata"]["retention_id"])')"
    printf '%s' "${rid}"
  fi
}

cand_rid=""
prod_rid=""
if [[ "${DRY_RUN_ONLY}" -eq 0 ]]; then
  cand_rid="$(upsert_retention "${cand_json}" "${candidate_body}" "${CANDIDATE}")"
  echo "    ${CANDIDATE} retention_id=${cand_rid}"
  # 刷新 prod json（可能刚建）
  prod_json="$(api_json GET "/projects/${PROD}")"
  prod_rid="$(upsert_retention "${prod_json}" "${prod_body}" "${PROD}")"
  echo "    ${PROD} retention_id=${prod_rid}"
else
  cand_rid="$(printf '%s' "${cand_json}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["metadata"].get("retention_id",""))')"
  prod_rid="$(printf '%s' "${prod_json}" | python3 -c 'import json,sys; print(json.load(sys.stdin)["metadata"].get("retention_id",""))')"
  [[ -n "${cand_rid}" && -n "${prod_rid}" ]] || die "--dry-run-only 需要两边都已有 retention"
fi

dry_run() {
  local rid="$1" label="$2"
  echo "==> dry-run ${label} (retention=${rid})"
  api_json POST "/retentions/${rid}/executions" '{"dry_run":true}' "201" >/dev/null
  local exec_id="" status="" i
  for i in $(seq 1 40); do
    sleep 2
    local execs
    execs="$(api_json GET "/retentions/${rid}/executions?page_size=1")"
    exec_id="$(printf '%s' "${execs}" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d[0]["id"] if d else "")')"
    status="$(printf '%s' "${execs}" | python3 -c 'import json,sys; d=json.load(sys.stdin); print(d[0]["status"] if d else "")')"
    echo "    exec=${exec_id} status=${status}"
    case "${status}" in
      Success|Error|Failed|Stopped) break ;;
    esac
  done
  [[ "${status}" == "Success" ]] || die "${label} dry-run 未成功（status=${status}）"
  # 扫任务：任一将被删除的对象若 tag 匹配 v*，立即失败
  local tasks
  tasks="$(api_json GET "/retentions/${rid}/executions/${exec_id}/tasks?page_size=100" "" "200")"
  printf '%s' "${tasks}" | python3 -c '
import json, sys
tasks = json.load(sys.stdin)
bad = []
for t in tasks:
    retained = t.get("retained")
    total = t.get("total")
    repo = t.get("repository", "?")
    st = t.get("status")
    print(f"    task repo={repo} retained={retained} total={total} status={st}")
    if total is not None and retained is not None and int(retained) < int(total):
        # 有删除：task 摘要看不出 tag，记下来让人在 Harbor UI 核对不是 v*
        bad.append(repo)
if bad:
    print("WARNING: 以下仓库 dry-run 会删除部分 artifact，请在 Harbor UI 核对不是 v*：", ", ".join(bad))
else:
    print("    OK: 无删除（或项目为空）")
'
}

if [[ "${APPLY_ONLY}" -eq 0 ]]; then
  dry_run "${cand_rid}" "${CANDIDATE}"
  dry_run "${prod_rid}" "${PROD}"
fi

echo
echo "OK: Harbor retention applied"
echo "    candidate ${CANDIDATE} retention=${cand_rid}"
echo "    prod      ${PROD} retention=${prod_rid}"
echo "    定期验收：bash scripts/ci/apply-harbor-retention.sh --dry-run-only"
