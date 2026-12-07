#!/usr/bin/env bash
# GitLab 发版镜像单目标构建（对标 .github/workflows/image.yml 的 image job）。
#
# 用法: CMD=admin-api CONTEXT=. DOCKERFILE=deploy/docker/Dockerfile \
#         bash scripts/ci/gitlab-image.sh
#
# 顺序与 GitHub 一致：按 digest 推送 → Trivy → SBOM → 打 tag → 可选 cosign。
# 需要 Runner 能访问 Docker（sock 或 DinD），以及 CI 变量：
#   IMAGE_REGISTRY / IMAGE_REGISTRY_USERNAME / IMAGE_REGISTRY_PASSWORD
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

CMD="${CMD:?CMD required}"
CONTEXT="${CONTEXT:?CONTEXT required}"
DOCKERFILE="${DOCKERFILE:?DOCKERFILE required}"
REGISTRY="${IMAGE_REGISTRY:?设置 CI 变量 IMAGE_REGISTRY（GitLab 不用 GHCR 默认令牌）}"
NS="${IMAGE_NAMESPACE:-admin_frame}"
NS="$(printf '%s' "${NS}" | tr '[:upper:]' '[:lower:]')"
PLATFORMS="${PLATFORMS:-linux/amd64,linux/arm64}"
TRIVY_VERSION="${TRIVY_VERSION:-0.70.0}"
COSIGN_VERSION="${COSIGN_VERSION:-v2.4.1}"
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
if [[ -n "${mirror}" && "${mirror}" != "-" ]]; then
  cfg="$(mktemp)"
  printf '[registry."docker.io"]\n  mirrors = ["%s"]\n' "${mirror}" > "${cfg}"
  create_args+=(--config "${cfg}" --driver-opt "image=${mirror}/moby/buildkit:buildx-stable-1")
  echo "==> buildkit mirror=${mirror}"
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
trivy image --cache-dir "${TRIVY_CACHE_DIR}" --severity CRITICAL,HIGH --ignore-unfixed --exit-code 1 "${IMAGE}@${DIGEST}"
mkdir -p dist/sbom dist/images
trivy image --cache-dir "${TRIVY_CACHE_DIR}" --format cyclonedx --output "dist/sbom/sbom-${CMD}.cdx.json" "${IMAGE}@${DIGEST}"

tags=("${IMAGE}:${VERSION}")
if [[ -n "${CI_COMMIT_TAG:-}" ]]; then
  tags+=("${IMAGE}:${VERSION}-sha-${COMMIT}")
fi
for tag in "${tags[@]}"; do
  echo "==> ${tag} -> ${DIGEST}"
  docker buildx imagetools create -t "${tag}" "${IMAGE}@${DIGEST}"
  got="$(docker buildx imagetools inspect "${tag}" --format '{{.Manifest.Digest}}' 2>/dev/null | tr -d '"' | tr -d '\r')"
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
