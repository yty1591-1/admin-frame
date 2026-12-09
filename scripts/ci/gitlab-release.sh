#!/usr/bin/env bash
# GitLab 发布阶段入口（对标 .github/workflows/release.yml）。
# 用法: bash scripts/ci/gitlab-release.sh <plan|preflight|digests|verify|promote|staging|canary|rollout|rollback|notice>
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

CHART="${CHART:-deploy/helm/admin-frame}"
NAMESPACE="${RELEASE_NAMESPACE:-admin-frame}"
RELEASE="${RELEASE_NAME:-admin-frame}"
CANARY_RELEASE="${CANARY_RELEASE:-admin-frame-canary}"
REGISTRY="${IMAGE_REGISTRY:?IMAGE_REGISTRY required}"
IMAGE_NAMESPACE="$(printf '%s' "${IMAGE_NAMESPACE:-admin_frame}" | tr '[:upper:]' '[:lower:]')"
PROD_NAMESPACE="$(printf '%s' "${PROD_IMAGE_NAMESPACE:-admin_frame_prod}" | tr '[:upper:]' '[:lower:]')"

cmd="${1:-}"

install_helm() {
  if command -v helm >/dev/null 2>&1; then
    return 0
  fi
  local ver="v3.18.0"
  local dest="${ROOT}/.ci-tools/bin"
  mkdir -p "${dest}"
  curl -fsSL "https://get.helm.sh/helm-${ver}-linux-amd64.tar.gz" | tar -xz
  install -m 0755 linux-amd64/helm "${dest}/helm"
  export PATH="${dest}:${PATH}"
}

install_cosign() {
  local dest="${ROOT}/.ci-tools/bin"
  local ver="${COSIGN_VERSION:-v2.4.1}"
  mkdir -p "${dest}"
  if [[ ! -x "${dest}/cosign" ]]; then
    GOBIN="${dest}" go install "github.com/sigstore/cosign/v2/cmd/cosign@${ver}"
  fi
  export PATH="${dest}:${PATH}"
  export COSIGN_BIN="${dest}/cosign"
}

mark_release_attempt() {
  touch "${ROOT}/release-attempted"
}

kubeconfig() {
  local b64="${1:-}"
  local name="${2:-kubeconfig}"
  if [[ -z "${b64}" ]]; then
    echo "ERROR: ${name} 未配置，发布不允许在无集群访问时静默通过" >&2
    exit 1
  fi
  mkdir -p "${HOME}/.kube"
  printf '%s' "${b64}" | base64 -d > "${HOME}/.kube/config"
  chmod 600 "${HOME}/.kube/config"
}

registry_login() {
  if [[ -z "${IMAGE_REGISTRY_USERNAME:-}" || -z "${IMAGE_REGISTRY_PASSWORD:-}" ]]; then
    echo "ERROR: 需要 IMAGE_REGISTRY_USERNAME / IMAGE_REGISTRY_PASSWORD" >&2
    exit 1
  fi
  printf '%s' "${IMAGE_REGISTRY_PASSWORD}" | docker login "${REGISTRY}" -u "${IMAGE_REGISTRY_USERNAME}" --password-stdin
}

case "${cmd}" in
  plan)
    if [[ -n "${CI_COMMIT_TAG:-}" ]]; then
      version="${CI_COMMIT_TAG#v}"
      service="${RELEASE_SERVICE:-admin}"
      dry_run="false"
    else
      version="${RELEASE_VERSION:?手动发布需要变量 RELEASE_VERSION（如 1.4.2）}"
      service="${RELEASE_SERVICE:-admin}"
      dry_run="${DRY_RUN:-true}"
    fi
    if ! printf '%s' "${version}" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.-]+)?$'; then
      echo "ERROR: 版本号 '${version}' 不合法" >&2
      exit 1
    fi
    {
      echo "RELEASE_VERSION=${version}"
      echo "RELEASE_SERVICE=${service}"
      echo "DRY_RUN=${dry_run}"
    } > release.env
    echo "plan version=${version} service=${service} dry_run=${dry_run}"
    ;;
  preflight)
    bash scripts/ci/install-go-toolchain.sh
    export PATH="${GO_INSTALL_ROOT:-/usr/local}/go/bin:${PATH}"
    base="$(git describe --tags --abbrev=0 HEAD^ 2>/dev/null || echo main)"
    echo "migration base: ${base}"
    bash scripts/ci/check-migration-gate.sh --base "${base}"
    install_helm
    bash scripts/ci/check-release.sh
    ;;
  digests)
    # shellcheck disable=SC1091
    [[ -f release.env ]] && source release.env
    registry_login
    : > digests.env
    for pair in "admin:admin-api" "biz:biz-api" "c:c-api" "worker:worker" "tunnel:robot-tunnel" "migrate:migrate"; do
      key="${pair%%:*}"
      name="${pair##*:}"
      image="${REGISTRY}/${IMAGE_NAMESPACE}/${name}:${RELEASE_VERSION}"
      digest=""
      for attempt in 1 2 3 4 5; do
        digest="$(docker buildx imagetools inspect "${image}" --format '{{json .Manifest.Digest}}' 2>/dev/null | tr -d '"' | tr -d '\r' | tr -d '[:space:]')"
        if ! printf '%s' "${digest}" | grep -Eq '^sha256:[0-9a-f]{64}$'; then
          digest="$(docker buildx imagetools inspect "${image}" 2>/dev/null | awk '/^Digest:/{print $2; exit}' | tr -d '\r')"
        fi
        if printf '%s' "${digest}" | grep -Eq '^sha256:[0-9a-f]{64}$'; then
          break
        fi
        echo "    ${image} 尚未就绪（第 ${attempt}/5 次），20s 后重试"
        sleep 20
      done
      if ! printf '%s' "${digest}" | grep -Eq '^sha256:[0-9a-f]{64}$'; then
        echo "ERROR: ${image} 的 digest 不可用：'${digest}'" >&2
        exit 1
      fi
      echo "DIGEST_${key}=${digest}" | tee -a digests.env
    done
    ;;
  verify)
    # shellcheck disable=SC1091
    source digests.env
    install_cosign
    registry_login
    refs=()
    for pair in "admin:admin-api" "biz:biz-api" "c:c-api" "worker:worker" "tunnel:robot-tunnel" "migrate:migrate"; do
      key="${pair%%:*}"
      name="${pair##*:}"
      var="DIGEST_${key}"
      digest="${!var}"
      refs+=("${REGISTRY}/${IMAGE_NAMESPACE}/${name}@${digest}")
    done
    bash scripts/ci/verify-supply-chain.sh "${refs[@]}"
    ;;
  promote)
    # shellcheck disable=SC1091
    source release.env
    source digests.env
    mark_release_attempt
    install_cosign
    registry_login
    for pair in "admin:admin-api" "biz:biz-api" "c:c-api" "worker:worker" "tunnel:robot-tunnel" "migrate:migrate"; do
      key="${pair%%:*}"
      name="${pair##*:}"
      var="DIGEST_${key}"
      digest="${!var}"
      src="${REGISTRY}/${IMAGE_NAMESPACE}/${name}@${digest}"
      dst="${REGISTRY}/${PROD_NAMESPACE}/${name}:${RELEASE_VERSION}"
      bash scripts/ci/promote-image.sh "${src}" "${dst}"
    done
    ;;
  rollback)
    if [[ ! -f "${ROOT}/release-attempted" ]]; then
      echo "未进入金丝雀、全量或镜像提升步骤，跳过回滚"
      exit 0
    fi
    install_helm
    kubeconfig "${KUBE_CONFIG_PRODUCTION:-}" KUBE_CONFIG_PRODUCTION
    helm uninstall "${CANARY_RELEASE}" --namespace "${NAMESPACE}" --ignore-not-found --wait || true
    helm history "${RELEASE}" --namespace "${NAMESPACE}" --max 5 || true
    if ! helm rollback "${RELEASE}" 0 --namespace "${NAMESPACE}" --wait --timeout 10m; then
      echo "ERROR: 自动回滚失败，按 docs/runbooks/release-rollback.md 人工介入" >&2
      exit 1
    fi
    if [[ -n "${PROD_BASE_URL:-}" ]]; then
      bash scripts/ci/release-smoke.sh "${PROD_BASE_URL}"
    fi
    ;;
  staging|canary|rollout)
    # shellcheck disable=SC1091
    source release.env
    source digests.env
    install_helm
    if [[ "${cmd}" == "staging" ]]; then
      kubeconfig "${KUBE_CONFIG_STAGING:-}" KUBE_CONFIG_STAGING
      helm upgrade --install "${RELEASE}" "${CHART}" \
        --namespace "${NAMESPACE}" --create-namespace \
        -f "${CHART}/values-staging.yaml" \
        --set image.registry="${REGISTRY}" \
        --set image.namespace="${IMAGE_NAMESPACE}" \
        --set image.tag="${RELEASE_VERSION}" \
        --set workloads.admin.image.digest="${DIGEST_admin}" \
        --set workloads.biz.image.digest="${DIGEST_biz}" \
        --set workloads.c.image.digest="${DIGEST_c}" \
        --set workloads.worker.image.digest="${DIGEST_worker}" \
        --set workloads.tunnel.image.digest="${DIGEST_tunnel}" \
        --set migrate.image.digest="${DIGEST_migrate}" \
        --atomic --wait --timeout 15m --history-max 10
      if [[ -n "${STAGING_MIGRATE_DSN:-}" ]]; then
        bash scripts/ci/check-migration-gate.sh --stage post
      fi
      bash scripts/ci/release-smoke.sh "${STAGING_BASE_URL:?STAGING_BASE_URL required}" "${RELEASE_VERSION}"
    elif [[ "${cmd}" == "canary" ]]; then
      mark_release_attempt
      kubeconfig "${KUBE_CONFIG_PRODUCTION:-}" KUBE_CONFIG_PRODUCTION
      service="${RELEASE_SERVICE}"
      case "${service}" in
        admin) digest="${DIGEST_admin}" ;;
        biz) digest="${DIGEST_biz}" ;;
        c) digest="${DIGEST_c}" ;;
        worker) digest="${DIGEST_worker}" ;;
        *) echo "ERROR: 未知金丝雀端 '${service}'" >&2; exit 1 ;;
      esac
      args=()
      for key in admin biz c worker; do
        if [[ "${key}" == "${service}" ]]; then value=true; else value=false; fi
        args+=(--set "workloads.${key}.enabled=${value}")
      done
      helm upgrade --install "${CANARY_RELEASE}" "${CHART}" \
        --namespace "${NAMESPACE}" --create-namespace \
        -f "${CHART}/values-prod.yaml" \
        -f "${CHART}/values-canary.yaml" \
        --set fullnameOverride="${CANARY_RELEASE}" \
        --set image.registry="${REGISTRY}" \
        --set image.namespace="${IMAGE_NAMESPACE}" \
        --set image.tag="${RELEASE_VERSION}" \
        --set "workloads.${service}.image.digest=${digest}" \
        "${args[@]}" \
        --atomic --wait --timeout 15m --history-max 5
      bash scripts/ci/release-smoke.sh "${CANARY_BASE_URL:?CANARY_BASE_URL required}" "${RELEASE_VERSION}"
      export CANARY_EXTRA_SELECTOR="namespace=\"${NAMESPACE}\",pod=~\"${CANARY_RELEASE}-${service}-.*\""
      bash scripts/ci/release-canary-gate.sh
    elif [[ "${cmd}" == "rollout" ]]; then
      mark_release_attempt
      kubeconfig "${KUBE_CONFIG_PRODUCTION:-}" KUBE_CONFIG_PRODUCTION
      helm uninstall "${CANARY_RELEASE}" --namespace "${NAMESPACE}" --ignore-not-found --wait || true
      helm upgrade --install "${RELEASE}" "${CHART}" \
        --namespace "${NAMESPACE}" --create-namespace \
        -f "${CHART}/values-prod.yaml" \
        --set image.registry="${REGISTRY}" \
        --set image.namespace="${IMAGE_NAMESPACE}" \
        --set image.tag="${RELEASE_VERSION}" \
        --set workloads.admin.image.digest="${DIGEST_admin}" \
        --set workloads.biz.image.digest="${DIGEST_biz}" \
        --set workloads.c.image.digest="${DIGEST_c}" \
        --set workloads.worker.image.digest="${DIGEST_worker}" \
        --set workloads.tunnel.image.digest="${DIGEST_tunnel}" \
        --set migrate.image.digest="${DIGEST_migrate}" \
        --atomic --wait --timeout 20m --history-max 10
      bash scripts/ci/release-smoke.sh "${PROD_BASE_URL:?PROD_BASE_URL required}" "${RELEASE_VERSION}"
      export CANARY_EXTRA_SELECTOR="namespace=\"${NAMESPACE}\",pod=~\"${RELEASE}-${RELEASE_SERVICE}-.*\""
      bash scripts/ci/release-canary-gate.sh
    fi
    ;;
  notice)
    # shellcheck disable=SC1091
    [[ -f release.env ]] && source release.env
    if [[ "${DRY_RUN:-true}" == "true" ]]; then
      echo "未执行部署：dry_run=true"
    elif [[ "${RELEASE_ENABLED:-}" != "true" ]]; then
      echo "未执行部署：RELEASE_ENABLED 未设为 true"
    else
      echo "发布开关已开启，本 job 仅作说明"
    fi
    ;;
  *)
    echo "usage: $0 <plan|preflight|digests|verify|promote|staging|canary|rollout|rollback|notice>" >&2
    exit 2
    ;;
esac
