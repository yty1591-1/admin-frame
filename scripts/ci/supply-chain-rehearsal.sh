#!/usr/bin/env bash
# 供应链等价演练（ENT-19，手动执行，不进 make ci）。
#
# 背景：keyless 签名依赖 GitHub Actions 的 OIDC（Fulcio 证书 + Rekor），本地无法复现。
# 本脚本用「本地 registry + 本地密钥对」把**除 OIDC 之外**的每一步真跑一遍：
#   1. 按 digest 签名 → 用同一公钥验签通过（证明 cosign 链路与 digest 语义正确）；
#   2. 换一把公钥验签必须失败（证明不是「有签名就放行」）；
#   3. 未签名 digest 必须失败；
#   4. 同一 tag 被改指向新 digest 后，旧 digest 的签名不能用于新 digest（证明为什么必须签 digest）；
#   5. SBOM attestation 可取回，载荷可解码且 bomFormat=CycloneDX（与 verify-supply-chain.sh 同口径）；
#   6. verify-supply-chain.sh 的控制流：cosign 成功→放行，失败→中止；tag 引用与通配身份在执行前即被拒。
#
# 明确不覆盖：keyless（OIDC→Fulcio→Rekor）与 GitHub OIDC 身份匹配，只能在 CI 首跑验证，
# 见 docs/release/supply-chain.md「验证边界」。
#
# 依赖：docker；首次需联网拉取 cosign / registry / alpine 镜像。
# 用法: bash scripts/ci/supply-chain-rehearsal.sh [--port 5055]
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

PORT=5055
while [[ "$#" -gt 0 ]]; do
  case "$1" in
    --port) PORT="${2:?--port 需要值}"; shift 2 ;;
    *) echo "unknown arg: $1" >&2; exit 2 ;;
  esac
done

COSIGN_IMAGE="${COSIGN_IMAGE:-ghcr.io/sigstore/cosign/cosign:v2.4.1}"
REGISTRY_IMAGE="${REGISTRY_IMAGE:-registry:2}"
PROBE_IMAGE="${PROBE_IMAGE:-alpine:3.24}"
# 「另一份内容」的镜像：必须与 PROBE_IMAGE 不同，否则 digest 相同、用例失效。
ALT_IMAGE="${ALT_IMAGE:-alpine:3.20}"
# 仅用于 promote 反例：证明「只搬镜像 tag 的工具会丢签名」。
CRANE_IMAGE="${CRANE_IMAGE:-gcr.io/go-containerregistry/crane:latest}"
WORK="${ROOT}/tmp-supply-chain"
CONTAINER="admin-frame-sc-rehearsal-${PORT}"
PASS=0
FAILED=0

# MSYS（Git Bash）会把 /work 这类容器内路径改写成 Windows 路径，必须关掉。
if [[ -n "${MSYSTEM:-}" ]]; then
  export MSYS_NO_PATHCONV=1
  MOUNT="$(pwd -W)"
else
  MOUNT="${ROOT}"
fi

pass() {
  echo "  PASS: $*"
  PASS=$((PASS + 1))
}
fail() {
  echo "  FAIL: $*" >&2
  FAILED=$((FAILED + 1))
}

cleanup() {
  docker rm -f "${CONTAINER}" >/dev/null 2>&1 || true
}
trap cleanup EXIT

command -v docker >/dev/null 2>&1 || {
  echo "ERROR: 需要 docker（本地 registry + cosign 容器）" >&2
  exit 1
}

rm -rf "${WORK}"
mkdir -p "${WORK}"

echo "==> 启动本地 registry (:${PORT})"
docker rm -f "${CONTAINER}" >/dev/null 2>&1 || true
docker run -d --rm --name "${CONTAINER}" -p "${PORT}:5000" "${REGISTRY_IMAGE}" >/dev/null
for _ in $(seq 1 30); do
  if curl -fsS "http://localhost:${PORT}/v2/" >/dev/null 2>&1; then break; fi
  sleep 1
done
curl -fsS "http://localhost:${PORT}/v2/" >/dev/null 2>&1 || {
  echo "ERROR: 本地 registry 未就绪（端口 ${PORT} 被占用？）" >&2
  exit 1
}

# cosign 优先用宿主机二进制；没有就用容器（容器内访问宿主 registry 用 host.docker.internal）。
if command -v cosign >/dev/null 2>&1; then
  CSIGN_HOST="localhost:${PORT}"
  cosign_run() { cosign "$@"; }
else
  CSIGN_HOST="host.docker.internal:${PORT}"
  # shellcheck disable=SC2317
  cosign_run() {
    docker run --rm -i -e COSIGN_PASSWORD=rehearsal \
      --add-host host.docker.internal:host-gateway \
      -v "${MOUNT}:/work" -w /work "${COSIGN_IMAGE}" "$@"
  }
fi
INSECURE=(--allow-http-registry --allow-insecure-registry)
# 宿主侧访问同一 registry 用 127.0.0.1（docker CLI 对 localhost 允许明文，
# 对 host.docker.internal 强制 HTTPS）。容器侧才用 CSIGN_HOST。
LOCALHOST_HOST="127.0.0.1:${PORT}"

echo "==> 推送探针镜像"
docker pull -q "${PROBE_IMAGE}" >/dev/null
docker tag "${PROBE_IMAGE}" "localhost:${PORT}/ent19/probe:1"
DIGEST="$(docker push "localhost:${PORT}/ent19/probe:1" 2>&1 | grep -oE 'sha256:[0-9a-f]{64}' | head -n 1)"
[[ "${DIGEST}" =~ ^sha256:[0-9a-f]{64}$ ]] || {
  echo "ERROR: 未能取得 digest" >&2
  exit 1
}
REF="${CSIGN_HOST}/ent19/probe@${DIGEST}"
echo "    probe digest: ${DIGEST}"

echo "==> 生成演练密钥对"
cosign_run generate-key-pair --output-key-prefix "tmp-supply-chain/ent19" >/dev/null
cosign_run generate-key-pair --output-key-prefix "tmp-supply-chain/other" >/dev/null

echo "==> 1) 按 digest 签名"
if cosign_run sign --key tmp-supply-chain/ent19.key --tlog-upload=false "${INSECURE[@]}" --yes "${REF}" >/dev/null 2>&1; then
  pass "sign ${DIGEST}"
else
  fail "sign ${DIGEST}"
fi

echo "==> 2) 同一公钥验签必须通过"
if cosign_run verify --key tmp-supply-chain/ent19.pub --insecure-ignore-tlog=true "${INSECURE[@]}" "${REF}" >/dev/null 2>&1; then
  pass "verify with matching public key"
else
  fail "verify with matching public key"
fi

echo "==> 3) 另一把公钥验签必须失败"
if cosign_run verify --key tmp-supply-chain/other.pub --insecure-ignore-tlog=true "${INSECURE[@]}" "${REF}" >/dev/null 2>&1; then
  fail "verify with a foreign key must fail"
else
  pass "foreign key rejected"
fi

echo "==> 4) 未签名 digest 必须失败"
# 必须用**不同内容**的镜像：同一内容 → 同一 digest → 会命中步骤 1 的签名，测不出「未签名」。
docker pull -q "${ALT_IMAGE}" >/dev/null
docker tag "${ALT_IMAGE}" "localhost:${PORT}/ent19/unsigned:1"
UNSIGNED="$(docker push "localhost:${PORT}/ent19/unsigned:1" 2>&1 | grep -oE 'sha256:[0-9a-f]{64}' | head -n 1)"
if [[ "${UNSIGNED}" == "${DIGEST}" ]]; then
  fail "探针镜像内容相同（${PROBE_IMAGE} vs ${ALT_IMAGE}），无法构造未签名用例"
elif cosign_run verify --key tmp-supply-chain/ent19.pub --insecure-ignore-tlog=true "${INSECURE[@]}" \
  "${CSIGN_HOST}/ent19/unsigned@${UNSIGNED}" >/dev/null 2>&1; then
  fail "unsigned image must be rejected"
else
  pass "unsigned digest rejected"
fi

echo "==> 5) 同 tag 改指向新 digest 后，旧签名不能用于新 digest"
# 把 probe:1 改指向另一份内容（模拟「tag 被替换 / 供应链投毒」），再拿旧签名去验新 digest。
docker tag "${ALT_IMAGE}" "localhost:${PORT}/ent19/probe:1"
MOVED="$(docker push "localhost:${PORT}/ent19/probe:1" 2>&1 | grep -oE 'sha256:[0-9a-f]{64}' | head -n 1)"
if [[ -z "${MOVED}" || "${MOVED}" == "${DIGEST}" ]]; then
  fail "tag 重推后 digest 未变，用例构造失败"
elif cosign_run verify --key tmp-supply-chain/ent19.pub --insecure-ignore-tlog=true "${INSECURE[@]}" \
  "${CSIGN_HOST}/ent19/probe@${MOVED}" >/dev/null 2>&1; then
  fail "moved tag must not inherit the old signature"
else
  pass "moved tag does not inherit the old signature"
fi

echo "==> 6) SBOM attestation 与载荷内容"
cat >"${WORK}/sbom-probe.cdx.json" <<'JSON'
{
  "bomFormat": "CycloneDX",
  "specVersion": "1.6",
  "version": 1,
  "metadata": { "tools": [{ "name": "ent19-rehearsal" }] },
  "components": [{ "type": "library", "name": "alpine", "version": "3.24" }]
}
JSON
if cosign_run attest --key tmp-supply-chain/ent19.key --tlog-upload=false --type cyclonedx \
  --predicate tmp-supply-chain/sbom-probe.cdx.json "${INSECURE[@]}" --yes "${REF}" >/dev/null 2>&1; then
  pass "attest --type cyclonedx"
else
  fail "attest --type cyclonedx"
fi
ATT="$(cosign_run verify-attestation --key tmp-supply-chain/ent19.pub --insecure-ignore-tlog=true \
  --type cyclonedx "${INSECURE[@]}" --output json "${REF}" 2>&1 || true)"
PAYLOAD_B64="$(printf '%s' "${ATT}" | tr -d '\n' | sed -n 's/.*"payload":"\([^"]*\)".*/\1/p' | head -n 1)"
if [[ -n "${PAYLOAD_B64}" ]] &&
  printf '%s' "${PAYLOAD_B64}" | base64 -d 2>/dev/null | grep -q '"bomFormat"' &&
  printf '%s' "${PAYLOAD_B64}" | base64 -d 2>/dev/null | grep -q 'CycloneDX'; then
  pass "attestation payload is CycloneDX（与 verify-supply-chain.sh 同口径）"
else
  fail "attestation payload parsing（verify-supply-chain.sh 会因此拒绝发布）"
fi

echo "==> 7) verify-supply-chain.sh 控制流（假 cosign）"
FAKE_DIR="${WORK}/fakebin"
mkdir -p "${FAKE_DIR}"
cat >"${FAKE_DIR}/cosign" <<'FAKE'
#!/usr/bin/env bash
# 只用于验证脚本控制流：按 FAKE_COSIGN_EXIT 返回。
if [[ "${1:-}" == "verify-attestation" ]]; then
  printf '{"payloadType":"application/vnd.in-toto+json","payload":"%s"}\n' \
    "$(printf '{"predicate":{"bomFormat":"CycloneDX"}}' | base64 | tr -d '\n')"
  exit "${FAKE_COSIGN_EXIT:-0}"
fi
exit "${FAKE_COSIGN_EXIT:-0}"
FAKE
chmod +x "${FAKE_DIR}/cosign"

export GITHUB_REPOSITORY="acme/admin-frame"
if COSIGN_BIN=cosign PATH="${FAKE_DIR}:${PATH}" bash scripts/ci/verify-supply-chain.sh "${REF}" >/dev/null 2>&1; then
  pass "verify-supply-chain: cosign 成功时放行"
else
  fail "verify-supply-chain: cosign 成功时应当放行"
fi
if COSIGN_BIN=cosign FAKE_COSIGN_EXIT=1 PATH="${FAKE_DIR}:${PATH}" \
  bash scripts/ci/verify-supply-chain.sh "${REF}" >/dev/null 2>&1; then
  fail "verify-supply-chain: cosign 失败时必须中止"
else
  pass "verify-supply-chain: cosign 失败时中止"
fi
if COSIGN_BIN=cosign PATH="${FAKE_DIR}:${PATH}" \
  bash scripts/ci/verify-supply-chain.sh "${CSIGN_HOST}/ent19/probe:1" >/dev/null 2>&1; then
  fail "verify-supply-chain: tag 引用必须被拒绝"
else
  pass "verify-supply-chain: 拒绝 tag 引用"
fi
if COSIGN_BIN=cosign COSIGN_IDENTITY_REGEXP='.*' PATH="${FAKE_DIR}:${PATH}" \
  bash scripts/ci/verify-supply-chain.sh "${REF}" >/dev/null 2>&1; then
  fail "verify-supply-chain: 通配身份必须被拒绝"
else
  pass "verify-supply-chain: 拒绝通配身份"
fi

echo "==> 8) REL-D01: 候选 → 生产按 digest promote（cosign copy 而非 crane copy）"
# 这一节验证 promote-image.sh 的核心保证：复制后目标仓库**必须**保有签名与 attestation。
# 2026-11-29 实测：crane copy 能让 digest 一致，但 .sig/.att 不跟过来，
# 目标侧 cosign verify 报 "no signatures found"。若只断言 digest，这个坑会一路带到生产。
#
# 视角差异（踩过）：cosign 在容器里跑，访问 registry 用 host.docker.internal；
# 而 promote-image.sh 用宿主侧 docker buildx 解析 digest，只能访问 localhost。
# 两者指向同一 registry，但地址字符串不同，混用会让 --check 在宿主侧连不上。
PROMOTE_HOST="localhost:${PORT}"
PROMOTE_SRC="${PROMOTE_HOST}/ent19/probe@${DIGEST}"
PROMOTE_DST="${PROMOTE_HOST}/ent19-prod/probe:1"
PROMOTE_SRC_FOR_COSIGN="${CSIGN_HOST}/ent19/probe@${DIGEST}"
PROMOTE_DST_FOR_COSIGN="${CSIGN_HOST}/ent19-prod/probe:1"
export PROMOTE_INSECURE=1

# 8a) 正常 promote 必须成功（cosign 侧用容器可达地址）
if cosign_run copy "${INSECURE[@]}" --force "${PROMOTE_SRC_FOR_COSIGN}" "${PROMOTE_DST_FOR_COSIGN}" >/dev/null 2>&1; then
  pass "cosign copy 候选 -> 生产"
else
  fail "cosign copy 候选 -> 生产"
fi

# 8b) 目标仓库验签必须通过（证明 .sig 跟过来了）
if cosign_run verify --key tmp-supply-chain/ent19.pub --insecure-ignore-tlog=true "${INSECURE[@]}" \
  "${CSIGN_HOST}/ent19-prod/probe@${DIGEST}" >/dev/null 2>&1; then
  pass "promote 后目标仓库验签通过（签名随复制迁移）"
else
  fail "promote 后目标仓库验签失败（签名未迁移，生产会拒绝部署）"
fi

# 8c) 目标仓库的 SBOM attestation 必须可取回（SC-06 要求的同源保证）
if cosign_run verify-attestation --key tmp-supply-chain/ent19.pub --insecure-ignore-tlog=true \
  --type cyclonedx "${INSECURE[@]}" "${CSIGN_HOST}/ent19-prod/probe@${DIGEST}" >/dev/null 2>&1; then
  pass "promote 后 SBOM attestation 可取回"
else
  fail "promote 后 SBOM attestation 丢失"
fi

# 8d) 反例：只用 crane 搬镜像 tag，签名必须丢失。
# 这一组存在的意义是「证明断言有效」——如果哪天 cosign 改变了存储方式，
# 或者有人把 promote-image.sh 换成 crane，8b 会失败而这里会提醒原因。
#
# crane 的行为与 cosign 不同：对非 TLS registry 必须显式 --insecure，
# 且它同样把注册表当 HTTPS 优先，地址必须与「宿主可达」一致（--network host 下用 localhost）。
if docker run --rm --network host "${CRANE_IMAGE}" copy --insecure \
  "${PROMOTE_SRC}" "${PROMOTE_HOST}/ent19-crane/probe:1" >/dev/null 2>&1; then
  if cosign_run verify --key tmp-supply-chain/ent19.pub --insecure-ignore-tlog=true "${INSECURE[@]}" \
    "${CSIGN_HOST}/ent19-crane/probe@${DIGEST}" >/dev/null 2>&1; then
    # 若 crane 竟然带上了签名，说明我们对其行为的假设不再成立，必须显式报错而不是静默通过。
    fail "crane copy 竟然迁移了签名 —— 与 2026-11-29 实测不符，请重新评估 promote 的选型依据"
  else
    pass "crane copy 丢签名（反证：promote 必须用 cosign copy）"
  fi
  # 反例还要求 promote-image.sh --check 能识别这种「digest 对但签名丢」的状态。
  if PROMOTE_INSECURE=1 bash scripts/ci/promote-image.sh --check \
    "${PROMOTE_SRC}" "${PROMOTE_HOST}/ent19-crane/probe:1" >/dev/null 2>&1; then
    fail "promote-image.sh --check 未能识别 crane 复制的丢签名状态"
  else
    pass "promote-image.sh --check 识别出丢签名（digest 一致也不放行）"
  fi
else
  fail "crane copy 未能执行（反例无法构造，promote 选型依据缺少实证）"
fi

# 8e) promote-image.sh 的控制流
# 引用形态不对时必须拒绝：按 tag 取源是 TOCTOU，目标写 digest 不是 promote。
if PROMOTE_INSECURE=1 bash scripts/ci/promote-image.sh "${PROMOTE_HOST}/ent19/probe:1" "${PROMOTE_DST}" >/dev/null 2>&1; then
  fail "promote-image.sh 必须拒绝按 tag 取源"
else
  pass "promote-image.sh 拒绝 tag 源（TOCTOU）"
fi
if PROMOTE_INSECURE=1 bash scripts/ci/promote-image.sh "${PROMOTE_SRC}" "${PROMOTE_DST}@${DIGEST}" >/dev/null 2>&1; then
  fail "promote-image.sh 必须拒绝 digest 目标"
else
  pass "promote-image.sh 拒绝 digest 目标"
fi
# 源与目标同仓库时必须拒绝：否则「候选/生产隔离」形同虚设。
if PROMOTE_INSECURE=1 bash scripts/ci/promote-image.sh "${PROMOTE_SRC}" "${PROMOTE_HOST}/ent19/probe:2" >/dev/null 2>&1; then
  fail "promote-image.sh 必须拒绝同仓库 promote（RELS-16）"
else
  pass "promote-image.sh 拒绝同仓库 promote"
fi
# --check 在正确 promote 之后必须通过（宿主侧地址）
if PROMOTE_INSECURE=1 bash scripts/ci/promote-image.sh --check "${PROMOTE_SRC}" "${PROMOTE_DST}" >/dev/null 2>&1; then
  pass "promote-image.sh --check 对已 promote 的对象通过"
else
  fail "promote-image.sh --check 对已 promote 的对象应当通过"
fi

echo "==> 9) REL-D03: 无 OIDC 平台的 key 模式（本地密钥对）"
# 视角陷阱（踩过两次，记在这里）：本机没有 cosign 二进制，必须用容器包一层。
# 容器以 --network host 运行时，里面的「宿主」就是 127.0.0.1，
# 因此地址要用 LOCALHOST_HOST，而不是给常规容器用的 CSIGN_HOST（host.docker.internal）。
# 用错会得到 "HTTP response to HTTPS client" —— 看起来像 registry 不支持明文，
# 实际是 docker 的 host.docker.internal 在 --network host 下解析到了容器自身。
KEY_PUB_REL="tmp-supply-chain/ent19.pub"
KEY_PUB_OTHER_REL="tmp-supply-chain/other.pub"

cat >"${WORK}/cosign-wrap" <<WRAP
#!/usr/bin/env bash
# COSIGN_REGISTRY_INSECURE=true 是 registry 客户端层开关，比 --allow-insecure-registry
# 更可靠：后者在某些子命令上不生效（verify-attestation 尤其明显）。
exec docker run --rm -i --network host \
  -v "${MOUNT}:/work" -w /work \
  -e COSIGN_PASSWORD=rehearsal -e COSIGN_REGISTRY_INSECURE=true \
  ${COSIGN_IMAGE} "\$@"
WRAP
chmod +x "${WORK}/cosign-wrap"
KEY_COSIGN_BIN="${WORK}/cosign-wrap"

# key 模式验签：与 keyless 走不同分支，必须真能验通。
if COSIGN_BIN="${KEY_COSIGN_BIN}" COSIGN_PUBLIC_KEY="${KEY_PUB_REL}" VERIFY_INSECURE_REGISTRY=1 \
  bash scripts/ci/verify-supply-chain.sh "${LOCALHOST_HOST}/ent19/probe@${DIGEST}" >"${WORK}/keymode.out" 2>&1; then
  pass "key 模式验签通过（无 OIDC 平台可用）"
else
  fail "key 模式验签失败：$(tail -n 2 "${WORK}/keymode.out" | tr '\n' ' ')"
fi

# 降级必须可见：输出里要有 WARNING，否则使用者会以为和 keyless 等价。
if grep -q 'WARNING' "${WORK}/keymode.out" 2>/dev/null; then
  pass "key 模式打印降级警告（REL-D03 可见）"
else
  fail "key 模式未打印降级警告，使用者会误以为与 keyless 等价"
fi

# 换一把公钥必须失败：证明 key 模式真的在校验，而不是「有签名就放行」。
if COSIGN_BIN="${KEY_COSIGN_BIN}" COSIGN_PUBLIC_KEY="${KEY_PUB_OTHER_REL}" VERIFY_INSECURE_REGISTRY=1 \
  bash scripts/ci/verify-supply-chain.sh "${LOCALHOST_HOST}/ent19/probe@${DIGEST}" >/dev/null 2>&1; then
  fail "key 模式用错公钥竟然通过（等于不校验）"
else
  pass "key 模式用错公钥被拒绝"
fi

# 公钥与 OIDC 身份混用必须拒绝：两种模式语义不同，混用会让人误判校验强度。
if COSIGN_BIN="${KEY_COSIGN_BIN}" COSIGN_PUBLIC_KEY="${KEY_PUB_REL}" COSIGN_IDENTITY_REGEXP='x' VERIFY_INSECURE_REGISTRY=1 \
  bash scripts/ci/verify-supply-chain.sh "${LOCALHOST_HOST}/ent19/probe@${DIGEST}" >/dev/null 2>&1; then
  fail "key 模式与 OIDC 身份混用竟然通过"
else
  pass "key 模式拒绝与 OIDC 身份混用"
fi

echo
echo "================ 演练结果 ================"
echo "PASS: ${PASS}    FAIL: ${FAILED}"
echo "未覆盖（必须由 CI 首跑验证）：keyless OIDC → Fulcio 证书 → Rekor 透明日志、GitHub 身份匹配"
echo "详见 docs/release/supply-chain.md「验证边界」"
[[ "${FAILED}" -eq 0 ]] || exit 1
