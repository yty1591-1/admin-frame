#!/usr/bin/env bash
# GitLab 发版镜像单目标构建（对标 .github/workflows/image.yml 的 image job）。
#
# 用法: CMD=admin-api CONTEXT=. DOCKERFILE=deploy/docker/Dockerfile \
#         bash scripts/ci/gitlab-image.sh
#
# 顺序与 GitHub 一致：按 digest 推送 → Trivy → SBOM → 打 tag → 可选 cosign。
# 需要 Runner 能访问 Docker（sock 或 DinD），以及 CI 变量：
#   IMAGE_REGISTRY / IMAGE_REGISTRY_USERNAME / IMAGE_REGISTRY_PASSWORD
# 同机 Harbor 直推（绕过公网 FRP）时设：
#   IMAGE_REGISTRY=172.16.120.97:18081
#   IMAGE_REGISTRY_INSECURE=true
# 宿主 dockerd 还需 insecure-registries 包含该地址（docker login 走 sock）。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

CMD="${CMD:?CMD required}"
CONTEXT="${CONTEXT:?CONTEXT required}"
DOCKERFILE="${DOCKERFILE:?DOCKERFILE required}"
REGISTRY="${IMAGE_REGISTRY:?设置 CI 变量 IMAGE_REGISTRY（GitLab 不用 GHCR 默认令牌）}"
# 允许误写成带 scheme 的 URL；docker/buildx 只要 host[:port]。
REGISTRY="${REGISTRY#https://}"
REGISTRY="${REGISTRY#http://}"
REGISTRY="${REGISTRY%/}"
NS="${IMAGE_NAMESPACE:-admin_frame}"
NS="$(printf '%s' "${NS}" | tr '[:upper:]' '[:lower:]')"
PLATFORMS="${PLATFORMS:-linux/amd64,linux/arm64}"
TRIVY_VERSION="${TRIVY_VERSION:-0.70.0}"
COSIGN_VERSION="${COSIGN_VERSION:-v2.4.1}"
REGISTRY_INSECURE="${IMAGE_REGISTRY_INSECURE:-false}"
export TRIVY_INSTALL_ROOT="${TRIVY_INSTALL_ROOT:-${ROOT}/.ci-tools/trivy}"
export TRIVY_CACHE_DIR="${TRIVY_CACHE_DIR:-${ROOT}/.cache/trivy}"
export TRIVY_DB_REPOSITORY="${TRIVY_DB_REPOSITORY:-public.ecr.aws/aquasecurity/trivy-db:2,ghcr.io/aquasecurity/trivy-db:2,aquasec/trivy-db:2}"
export TRIVY_JAVA_DB_REPOSITORY="${TRIVY_JAVA_DB_REPOSITORY:-public.ecr.aws/aquasecurity/trivy-java-db:1,ghcr.io/aquasecurity/trivy-java-db:1,aquasec/trivy-java-db:1}"

if [[ -z "${IMAGE_REGISTRY_USERNAME:-}" || -z "${IMAGE_REGISTRY_PASSWORD:-}" ]]; then
  echo "ERROR: 需要 IMAGE_REGISTRY_USERNAME 与 IMAGE_REGISTRY_PASSWORD（CI 变量，密码标为 Masked）" >&2
  exit 1
fi
if ! command -v docker >/dev/null 2>&1; then
  echo "ERROR: 未找到 docker。Runner 需挂载 docker.sock 或使用 DinD（与 integration job 相同前提）。" >&2
  exit 1
fi
if [[ -S /var/run/docker.sock && -z "${DOCKER_HOST:-}" ]]; then
  export DOCKER_HOST="unix:///var/run/docker.sock"
fi

if [[ -n "${CI_COMMIT_TAG:-}" ]]; then
  VERSION="${CI_COMMIT_TAG#v}"
else
  VERSION="sha-${CI_COMMIT_SHORT_SHA}"
fi
COMMIT="${CI_COMMIT_SHORT_SHA}"
BUILD_TIME="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
IMAGE="${REGISTRY}/${NS}/${CMD}"

echo "==> ${IMAGE} version=${VERSION}"
if [[ "${REGISTRY_INSECURE}" == "true" ]]; then
  echo "==> IMAGE_REGISTRY_INSECURE=true（buildkit/trivy 按 HTTP/insecure 访问 ${REGISTRY}）"
fi
printf '%s' "${IMAGE_REGISTRY_PASSWORD}" | docker login "${REGISTRY}" -u "${IMAGE_REGISTRY_USERNAME}" --password-stdin

if ! docker buildx version >/dev/null 2>&1; then
  echo "ERROR: docker buildx 不可用" >&2
  exit 1
fi

mirror="${DOCKERHUB_MIRROR:-docker.1ms.run}"
binfmt_image="tonistiigi/binfmt:latest"
if [[ -n "${mirror}" && "${mirror}" != "-" ]]; then
  binfmt_image="${mirror}/tonistiigi/binfmt:latest"
fi
docker run --privileged --rm "${binfmt_image}" --install all

builder="ci-${CI_JOB_ID:-local}"
docker buildx rm -f "${builder}" >/dev/null 2>&1 || true
create_args=(--name "${builder}" --driver docker-container --use)
cfg=""
need_cfg=0
if [[ -n "${mirror}" && "${mirror}" != "-" ]]; then
  need_cfg=1
fi
if [[ "${REGISTRY_INSECURE}" == "true" ]]; then
  need_cfg=1
fi
if [[ "${need_cfg}" -eq 1 ]]; then
  cfg="$(mktemp)"
  : > "${cfg}"
  if [[ -n "${mirror}" && "${mirror}" != "-" ]]; then
    printf '[registry."docker.io"]\n  mirrors = ["%s"]\n' "${mirror}" >> "${cfg}"
    create_args+=(--driver-opt "image=${mirror}/moby/buildkit:buildx-stable-1")
    echo "==> buildkit mirror=${mirror}"
  else
    echo "==> DOCKERHUB_MIRROR 为空或 '-'，buildkit 直连 docker.io"
  fi
  if [[ "${REGISTRY_INSECURE}" == "true" ]]; then
    # docker-container 驱动的 buildkitd 不读宿主 daemon.json，必须写进 buildkit 配置。
    printf '\n[registry."%s"]\n  http = true\n  insecure = true\n' "${REGISTRY}" >> "${cfg}"
  fi
  create_args+=(--config "${cfg}")
else
  echo "==> DOCKERHUB_MIRROR 为空或 '-'，buildkit 直连 docker.io"
fi
docker buildx create "${create_args[@]}"
if [[ -n "${cfg}" ]]; then
  rm -f "${cfg}"
fi

args=()
if [[ "${CMD}" == web-* ]]; then
  args+=(--build-arg "GIT_SHA=${CI_COMMIT_SHA}" --build-arg "APK_CACHE_BUSTER=${CI_PIPELINE_ID}")
else
  args+=(
    --build-arg "CMD=${CMD}"
    --build-arg "VERSION=${VERSION}"
    --build-arg "COMMIT=${COMMIT}"
    --build-arg "BUILD_TIME=${BUILD_TIME}"
  )
fi

meta="$(mktemp)"
docker buildx build \
  --platform "${PLATFORMS}" \
  --provenance=false \
  --target "${CMD}" \
  -f "${DOCKERFILE}" \
  "${args[@]}" \
  --output "type=image,name=${IMAGE},push-by-digest=true,push=true" \
  --metadata-file "${meta}" \
  "${CONTEXT}"

DIGEST="$(python3 - "${meta}" <<'PY'
import json, sys
data = json.load(open(sys.argv[1], encoding="utf-8"))
print(data.get("containerimage.digest", ""))
PY
)"
rm -f "${meta}"
if ! printf '%s' "${DIGEST}" | grep -Eq '^sha256:[0-9a-f]{64}$'; then
  echo "ERROR: 构建未产出合法 digest：'${DIGEST}'" >&2
  exit 1
fi
echo "==> 已构建（未打标签）：${IMAGE}@${DIGEST}"

bash scripts/ci/install-trivy.sh "${TRIVY_VERSION}"
export PATH="${TRIVY_INSTALL_ROOT}/bin:${PATH}"
trivy_args=(--cache-dir "${TRIVY_CACHE_DIR}")
if [[ "${REGISTRY_INSECURE}" == "true" ]]; then
  trivy_args+=(--insecure)
fi
trivy image "${trivy_args[@]}" --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 "${IMAGE}@${DIGEST}"
mkdir -p dist/sbom dist/images
trivy image "${trivy_args[@]}" --format cyclonedx --output "dist/sbom/sbom-${CMD}.cdx.json" "${IMAGE}@${DIGEST}"

# 多架构 OCI index 上部分 buildx 对 {{.Manifest.Digest}} 会吐出全文而非纯 digest。
inspect_image_digest() {
  local ref="$1"
  local raw got
  raw="$(docker buildx imagetools inspect "${ref}" --format '{{.Manifest.Digest}}' 2>/dev/null || true)"
  got="$(printf '%s' "${raw}" | tr -d '"' | tr -d '\r' | tr -d '[:space:]')"
  if printf '%s' "${got}" | grep -Eq '^sha256:[0-9a-f]{64}$'; then
    printf '%s' "${got}"
    return 0
  fi
  raw="$(docker buildx imagetools inspect "${ref}" 2>/dev/null || true)"
  got="$(printf '%s' "${raw}" | awk '/^Digest:/{print $2; exit}' | tr -d '\r')"
  if printf '%s' "${got}" | grep -Eq '^sha256:[0-9a-f]{64}$'; then
    printf '%s' "${got}"
    return 0
  fi
  return 1
}

tags=("${IMAGE}:${VERSION}")
if [[ -n "${CI_COMMIT_TAG:-}" ]]; then
  tags+=("${IMAGE}:${VERSION}-sha-${COMMIT}")
fi
for tag in "${tags[@]}"; do
  echo "==> ${tag} -> ${DIGEST}"
  docker buildx imagetools create -t "${tag}" "${IMAGE}@${DIGEST}"
  if ! got="$(inspect_image_digest "${tag}")"; then
    echo "ERROR: ${tag} 未能解析出合法 digest" >&2
    exit 1
  fi
  if [[ "${got}" != "${DIGEST}" ]]; then
    echo "ERROR: ${tag} 解析出 ${got}，与构建产物 ${DIGEST} 不一致" >&2
    exit 1
  fi
done
echo "==> 已打标并校验 digest 一致"

if [[ "${COSIGN_KEY_SIGNING:-}" == "true" ]]; then
  if [[ -z "${COSIGN_PRIVATE_KEY:-}" ]]; then
    echo "ERROR: COSIGN_KEY_SIGNING=true 但未配置 COSIGN_PRIVATE_KEY（RELS-18）" >&2
    exit 1
  fi
  cosign_dir="${ROOT}/.ci-tools/bin"
  mkdir -p "${cosign_dir}"
  if [[ ! -x "${cosign_dir}/cosign" ]]; then
    GOBIN="${cosign_dir}" go install "github.com/sigstore/cosign/v2/cmd/cosign@${COSIGN_VERSION}"
  fi
  key="$(mktemp)"
  trap 'rm -f "${key}"' EXIT
  printf '%s' "${COSIGN_PRIVATE_KEY}" > "${key}"
  chmod 600 "${key}"
  "${cosign_dir}/cosign" sign --yes --key "${key}" --tlog-upload=false "${IMAGE}@${DIGEST}"
  "${cosign_dir}/cosign" attest --yes --key "${key}" --tlog-upload=false \
    --type cyclonedx --predicate "dist/sbom/sbom-${CMD}.cdx.json" "${IMAGE}@${DIGEST}"
else
  echo "WARNING: 本平台无 OIDC，且未开启 COSIGN_KEY_SIGNING；镜像未签名（RELS-18）" >&2
  echo "开启方式：CI 变量 COSIGN_KEY_SIGNING=true + COSIGN_PRIVATE_KEY（Masked）" >&2
fi

printf '%s\n' "${DIGEST}" > "dist/images/${CMD}.digest"
echo "OK: ${CMD} ${DIGEST}"
