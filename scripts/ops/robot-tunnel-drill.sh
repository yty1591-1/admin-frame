#!/usr/bin/env bash
# 默认离线检查；真实变更必须显式给出执行开关与目标资源。
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
mode=offline
execute=false
context=""
namespace=""
resource=""
action=""
replicas=""
timeout=180s
usage() {
  cat <<'USAGE'
用法：robot-tunnel-drill.sh [--offline]
      robot-tunnel-drill.sh --live --execute --context NAME --namespace NAME \
        --resource statefulset/NAME --action scale --replicas N [--timeout 180s]
      robot-tunnel-drill.sh --live --execute --context NAME --namespace NAME \
        --resource statefulset/NAME --action rolling [--timeout 180s]
离线只校验模板，不访问集群；live 会变更明确指定的资源，不自动恢复副本数。
USAGE
}
fail() { printf '错误：%s\n' "$*" >&2; exit 2; }
while (($#)); do
  case "$1" in
    --offline) mode=offline; shift ;;
    --live) mode=live; shift ;;
    --execute) execute=true; shift ;;
    --context|--namespace|--resource|--action|--replicas|--timeout)
      (($# >= 2)) && [[ -n "$2" && "$2" != --* ]] || fail "$1 缺少参数"
      case "$1" in
        --context) context=$2 ;;
        --namespace) namespace=$2 ;;
        --resource) resource=$2 ;;
        --action) action=$2 ;;
        --replicas) replicas=$2 ;;
        --timeout) timeout=$2 ;;
      esac
      shift 2 ;;
    --help|-h) usage; exit 0 ;;
    *) fail "未知参数 $1" ;;
  esac
done
if [[ "$mode" == offline ]]; then
  [[ "$execute" == false && -z "$context$namespace$resource$action$replicas" ]] || fail "真实目标参数必须配合 --live"
  command -v helm >/dev/null || fail "离线检查需要 helm"
  chart="$root/deploy/helm/admin-frame"
  helm lint "$chart"
  rendered=$(helm template drill "$chart")
  # 默认 tunnel 未启用，因此不创建它的预算。
  ! grep -q 'name: drill-admin-frame-tunnel$' <<<"$rendered" || fail "默认配置意外启用 tunnel"
  common=(--set workloads.tunnel.enabled=true --set config.db.driver=mysql --set-string robotTunnelAffinity.mode=on)
  for n in 1 2 3; do
    rendered=$(helm template drill "$chart" "${common[@]}" --set "workloads.tunnel.replicas=$n" --set robotSessionSweep.enabled=true --set networkPolicy.enabled=true)
    tunnel_rendered=$(helm template drill "$chart" "${common[@]}" --set "workloads.tunnel.replicas=$n" --show-only templates/deployment-robot-tunnel.yaml)
    grep -q 'kind: StatefulSet' <<<"$tunnel_rendered"
    grep -q "replicas: $n$" <<<"$tunnel_rendered"
    ! grep -q 'kind: PodDisruptionBudget' <<<"$rendered" || fail "默认配置意外启用 PDB"
    grep -q 'clusterIP: None' <<<"$rendered"
    grep -q 'name: ROBOT_TUNNEL_HEADLESS_HOST' <<<"$rendered"
    grep -q 'name: ROBOT_TUNNEL_INTERNAL_PORT' <<<"$rendered"
    grep -q 'fieldPath: metadata.name' <<<"$rendered"
    grep -q 'fieldPath: status.podIP' <<<"$rendered"
    grep -q 'concurrencyPolicy: Forbid' <<<"$rendered"
    grep -q -- '-robot-session-sweep-max-batches=10' <<<"$rendered"
    printf '离线模板通过：replicas=%s（模板不包含实际 Pod 列表或 Pod DNS）\n' "$n"
  done
  expect_failure() {
    local expected=$1
    shift
    local rejection
    if rejection=$(helm template drill "$chart" "$@" 2>&1); then
      fail "非法配置未被拒绝：$expected"
    fi
    grep -q "$expected" <<<"$rejection" || { printf '%s\n' "$rejection" >&2; fail "失败原因不匹配"; }
  }
  expect_failure 'replicas > 1 requires' --set workloads.tunnel.enabled=true --set workloads.tunnel.replicas=2
  expect_failure 'requires StatefulSet' "${common[@]}" --set workloads.tunnel.statefulset.enabled=false
  expect_failure 'does not support HPA' "${common[@]}" --set workloads.tunnel.autoscaling.enabled=true
  expect_failure 'requires shared MySQL' --set workloads.tunnel.enabled=true --set-string robotTunnelAffinity.mode=on
  expect_failure 'requires the internal HTTP Service' "${common[@]}" --set workloads.tunnel.service.enabled=false
  expect_failure 'requires workloads.tunnel.tunnel.enabled' "${common[@]}" --set workloads.tunnel.tunnel.enabled=false
  expect_failure 'requires a valid internal container port' "${common[@]}" --set workloads.tunnel.port=0
  expect_failure 'requires workloads.worker.enabled' --set robotSessionSweep.enabled=true --set workloads.worker.enabled=false
  expect_failure 'robotSessionSweep requires shared MySQL' --set robotSessionSweep.enabled=true
  expect_failure 'is managed by the chart' "${common[@]}" --set 'env[0].name=ROBOT_TUNNEL_AFFINITY' --set-string 'env[0].value=off'
  printf '离线反例检查通过；真实扩缩容/重连/延迟 p50/p95：未采集。\n'
  exit 0
fi
[[ "$execute" == true && -n "$context" && -n "$namespace" ]] || fail "live 必须同时指定 --execute --context --namespace"
[[ "$context" != -* && "$namespace" =~ ^[a-z0-9]([-a-z0-9]*[a-z0-9])?$ ]] || fail "context/namespace 无效"
[[ "$resource" =~ ^statefulset/[a-z0-9]([-a-z0-9.]*[a-z0-9])?$ ]] || fail "必须给出具体 --resource statefulset/NAME"
[[ "$timeout" =~ ^[1-9][0-9]*(s|m)$ ]] || fail "timeout 须为正数秒或分钟"
case "$action" in
  scale) [[ "$replicas" =~ ^[1-9][0-9]*$ ]] || fail "scale 必须给出正整数 --replicas" ;;
  rolling) [[ -z "$replicas" ]] || fail "rolling 不接受 --replicas" ;;
  *) fail "live 必须指定 --action scale 或 rolling" ;;
esac
command -v kubectl >/dev/null || fail "live 需要 kubectl"
k=(kubectl --context "$context" --namespace "$namespace")
printf '真实演练：context=%s namespace=%s resource=%s action=%s\n' "$context" "$namespace" "$resource" "$action"
# 固定查指定对象；不使用当前 context、不按模糊标签批量修改。
"${k[@]}" get "$resource" -o wide
service=$("${k[@]}" get "$resource" -o jsonpath='{.spec.serviceName}')
[[ -n "$service" ]] || fail "StatefulSet 缺少 serviceName"
[[ $("${k[@]}" get "service/$service" -o jsonpath='{.spec.clusterIP}') == None ]] || fail "目标缺少 headless Service"
affinity=$("${k[@]}" get "$resource" -o jsonpath='{.spec.template.spec.containers[*].env[?(@.name=="ROBOT_TUNNEL_AFFINITY")].value}')
[[ "$affinity" == on ]] || fail "演练目标必须启用 ROBOT_TUNNEL_AFFINITY=on"
# 不能通过 PDB 推断 StatefulSet 控制器更新或 scale 操作安全。
if [[ "$action" == scale ]]; then
  "${k[@]}" scale "$resource" --replicas="$replicas"
else
  "${k[@]}" rollout restart "$resource"
fi
"${k[@]}" rollout status "$resource" --timeout="$timeout"
"${k[@]}" get "$resource" -o wide
printf '控制器就绪已检查；设备重连/亲和路由/延迟 p50/p95：未采集。按 runbook 采集设备与业务证据后再判定演练结果。\n'
