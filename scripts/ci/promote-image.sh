#!/usr/bin/env bash
# RELEASE_STANDARDS RELS-17 / §9.1 REL-D01：候选 → 生产按 digest promote。
#
# 为什么不能重新 build：
#   重新构建会让「被扫描的」「被签名的」「被测的」「被上线的」变成四个不同对象。
#   digest 一变，SBOM 与签名的断言全部指向别的东西，供应链保证归零。
#
# 为什么必须用 cosign copy 而不是 crane copy / skopeo copy：
#   cosign 把签名与 attestation 存成**同仓库下的独立 tag**
#   （sha256-<hex>.sig / sha256-<hex>.att），它们不在镜像 manifest 里。
#   因此只复制镜像 tag 的工具会得到「digest 一模一样、但目标仓库没有任何签名」的结果：
#
#     2026-11-29 实测（本地 registry）：
#       crane copy  candidate/app:v1 -> prod/app:v1
#         digest  一致（sha256:0f49f331…）
#         验签    Error: no signatures found（exit 10）
#       cosign copy candidate/app:v1 -> prod2/app:v1
#         digest  一致
#         .sig/.att 均在，验签 PASS
#
#   这个坑很难查：digest 对得上，看起来「复制正确」，实际生产侧验签全挂，
#   症状像「镜像被篡改」。所以本脚本先复制、再**实地核对目标仓库状态**。
#
# 用法:
#   bash scripts/ci/promote-image.sh <src@sha256:...> <dst:tag>
#   bash scripts/ci/promote-image.sh --check <src@sha256:...> <dst:tag>   # 只核对，不复制
#   PROMOTE_INSECURE=1 bash scripts/ci/promote-image.sh ...               # 本地演练
#
# 环境:
#   COSIGN_BIN          cosign 可执行文件（默认 cosign）
#   PROMOTE_INSECURE    1 时给 cosign 加 --allow-insecure-registry（仅本地 registry）
#   PROMOTE_CHECK_ATT  默认 1：核对目标仓库存在 .sig/.att（关掉等于放弃这项保证）
set -euo pipefail

COSIGN_BIN="${COSIGN_BIN:-cosign}"
PROMOTE_INSECURE="${PROMOTE_INSECURE:-0}"
PROMOTE_CHECK_ATT="${PROMOTE_CHECK_ATT:-1}"

die() {
  echo "ERROR: $*" >&2
  exit 1
}

CHECK_ONLY=0
args=()
for arg in "$@"; do
  case "${arg}" in
    --check) CHECK_ONLY=1 ;;
    --insecure) PROMOTE_INSECURE=1 ;;
    -*) die "未知参数: ${arg}" ;;
    *) args+=("${arg}") ;;
  esac
done

[[ "${#args[@]}" -eq 2 ]] || die "需要两个参数：<src@sha256:...> <dst:tag>（收到 ${#args[@]} 个）"
SRC="${args[0]}"
DST="${args[1]}"

# ---- 引用形态校验：先拒绝不可能正确的输入，不要等复制一半才失败 ----
# 源必须按 digest 固定。按 tag 取源意味着「复制时看到的内容」可能已不是「被扫描的内容」。
[[ "${SRC}" =~ ^[^[:space:]@]+@sha256:[0-9a-f]{64}$ ]] ||
  die "源必须是 <image>@sha256:<64 hex>，当前为 '${SRC}'（按 tag promote 会引入 TOCTOU，RELS-17）"

# 目标必须是 tag 形式。目标写 digest 等于「要求 registry 恰好已有该 digest」，
# 那不是 promote，是把「复制」和「证明」混为一谈。
[[ "${DST}" =~ ^[^[:space:]@]+:[^[:space:]@:]+$ ]] ||
  die "目标必须是 <image>:<tag>（tag 不得为空、不得含 @digest），当前为 '${DST}'"

SRC_REPO="${SRC%@*}"
SRC_DIGEST="${SRC##*@}"
SRC_HEX="${SRC_DIGEST#sha256:}"
DST_REPO="${DST%:*}"
DST_TAG="${DST##*:}"

[[ "${SRC_REPO}" != "${DST_REPO}" ]] ||
  die "源与目标是同一个仓库（'${SRC_REPO}'）：环境隔离要求候选与生产分属不同 repository（RELS-16）"

command -v docker >/dev/null 2>&1 ||
  die "需要 docker：promote 用 docker buildx imagetools 解析 digest（复用宿主的 registry 登录态）"

INSECURE=()
if [[ "${PROMOTE_INSECURE}" == "1" ]]; then
  INSECURE=(--allow-insecure-registry)
fi

# 解析某个 tag 指向的 digest。用 buildx imagetools（复用 docker 的登录态），
# 不引入 crane 依赖 —— 靠一个「只搬镜像」的工具来 promote 正是要避免的事。
resolve_digest() {
  local ref="$1" out
  out="$(docker buildx imagetools inspect "${ref}" --format '{{json .Manifest.Digest}}' 2>/dev/null |
    tr -d '"' | tr -d '\r' || true)"
  printf '%s' "${out}"
}

# 断言同一个 digest 在目标仓库可达，且签名/attestation 这些「随 cosign 走的 tag」也在。
# 这一步是防「digest 对但签名丢了」唯一有效的手段。
assert_promoted() {
  local fail=0

  local got
  got="$(resolve_digest "${DST}")"
  if [[ "${got}" != "${SRC_DIGEST}" ]]; then
    echo "ERROR: ${DST} 解析出 '${got}'，与源 ${SRC_DIGEST} 不一致 —— 说明内容被重建或替换（RELS-17）" >&2
    fail=1
  else
    echo "    OK: digest 一致（${SRC_DIGEST}）"
  fi

  if [[ "${PROMOTE_CHECK_ATT}" == "1" ]]; then
    # cosign 的 OCI 工件用 <algo>-<hex>.sig / .att 的 tag 命名。
    # 缺了它，生产侧 cosign verify 会报 no signatures found。
    local item tag
    for item in sig att; do
      tag="sha256-${SRC_HEX}.${item}"
      if resolve_digest "${DST_REPO}:${tag}" | grep -Eq '^sha256:[0-9a-f]{64}$'; then
        echo "    OK: ${item} artifact 存在（:${tag}）"
      else
        echo "ERROR: ${DST_REPO}:${tag} 不存在 —— 复制方式很可能用了只搬镜像的工具（crane / skopeo），签名没有跟过来（REL-D01）" >&2
        echo "       正确做法：cosign copy <src> <dst>" >&2
        fail=1
      fi
    done
  fi

  return "${fail}"
}

if [[ "${CHECK_ONLY}" -eq 1 ]]; then
  echo "==> 核对（不复制）: ${DST}"
  assert_promoted
  echo "OK: promote 状态正确（${DST} -> ${SRC_DIGEST}）"
  exit 0
fi

# cosign 的存在性只在「真的要复制」时才要求。
# --check 只核对目标仓库状态（digest + .sig/.att tag 是否存在），
# 不需要 cosign 二进制 —— 演练环境里 cosign 常常是容器化的。
if [[ "${CHECK_ONLY}" -eq 0 ]]; then
  command -v "${COSIGN_BIN}" >/dev/null 2>&1 ||
    die "${COSIGN_BIN} 不在 PATH 中；promote 必须用 cosign 才能带上签名与 attestation（REL-D01）"
fi

echo "==> promote: ${SRC}"
echo "         -> ${DST}"

# cosign copy 会复制镜像 manifest，并连带同 digest 的 .sig/.att。
# --force 让同名 tag 可被覆盖（发布重跑），digest 一致性断言在下面兜底。
"${COSIGN_BIN}" copy "${INSECURE[@]}" --force "${SRC}" "${DST}"

echo "==> 核对目标仓库实际状态"
assert_promoted

echo "OK: promoted ${DST_TAG} -> ${SRC_DIGEST}"
