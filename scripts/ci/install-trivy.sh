#!/usr/bin/env bash
# 多源重试安装 Trivy 二进制（CI-21）。
#
# 背景：aquasecurity/trivy-action 的第一步是 `Install Trivy`，内部调用
# aquasecurity/setup-trivy。它先查 actions cache（key 带版本号，升级即 miss），
# 未命中就 **clone github.com/aquasecurity/trivy 源码**来跑 contrib/install.sh。
# 自建 runner 上这一步必然失败（2026-11-29 Gitea run #36 / job 7298 实测）：
#   Cache not found for input keys: trivy-binary-v0.70.0-Linux-X64
#   [command]/usr/bin/git remote add origin https://github.com/aquasecurity/trivy
#   fatal: could not read Username for 'https://github.com': terminal prompts disabled
# 注入的 GITHUB_TOKEN 是 Gitea 签发的，对 github.com 无权限 → git fetch 401 →
# 重试 3 次（11s/20s 退避）后 exit 128，整个 Trivy 步骤连带失败。
#
# 解法：trivy-action 支持 `skip-setup-trivy: true` 跳过它自带的安装，而真正执行
# 扫描的 entrypoint.sh 只按 PATH 找 `trivy`（`TRIVY_CMD="${TRIVY_CMD:-trivy}"`）。
# 因此本脚本把官方 release 二进制装进 PATH，再让 workflow 传 skip 开关即可。
#
# 用法: bash scripts/ci/install-trivy.sh [版本]
#   版本缺省取 image.yml 的 COSIGN 同级约定值（见下方 DEFAULT_VERSION），
#   必须与 trivy-action 的 version 输入保持一致，否则扫描行为与预期不符。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

# 与 .github/workflows/image.yml 的 TRIVY_VERSION 保持一致（SB-07 版本钉扎）。
DEFAULT_VERSION="0.70.0"
VERSION="${1:-${TRIVY_VERSION:-${DEFAULT_VERSION}}}"
VERSION="${VERSION#v}"

WORK_DIR="$(mktemp -d)"
cleanup() { rm -rf "${WORK_DIR}"; }
trap cleanup EXIT INT TERM

case "$(uname -m)" in
  x86_64 | amd64) ARCH=x86_64; TRIVY_ARCH=64bit ;;
  aarch64 | arm64) ARCH=aarch64; TRIVY_ARCH=ARM64 ;;
  *)
    echo "error: 不支持的架构 $(uname -m)" >&2
    exit 1
    ;;
esac

STEM="trivy_${VERSION}_Linux-${TRIVY_ARCH}"
TARBALL="${STEM}.tar.gz"
TAG="v${VERSION}"

# 装到独立目录而不是 /usr/local/bin：与 Node 工具链同理，避免污染 runner harness；
# 只通过 GITHUB_PATH 前置，作用域限定在本 job。
TRIVY_ROOT="${TRIVY_INSTALL_ROOT:-/opt/trivy-toolchain}"
TRIVY_BIN="${TRIVY_ROOT}/bin"

if [ -x "${TRIVY_BIN}/trivy" ]; then
  if "${TRIVY_BIN}/trivy" --version 2>/dev/null | grep -q "Version: ${VERSION}"; then
    echo "==> trivy v${VERSION} 已存在于 ${TRIVY_ROOT}，跳过安装"
    if [ -n "${GITHUB_PATH:-}" ]; then
      echo "${TRIVY_BIN}" >>"${GITHUB_PATH}"
    fi
    export PATH="${TRIVY_BIN}:${PATH}"
    exit 0
  fi
fi

echo "==> 目标: trivy v${VERSION} linux/${ARCH}"

# 下载源：github.com 直连 + 反代。自建 runner 到 github.com 的 release 资产
# 通常需要反代（2026-11-29 实测 gh-proxy.com 返回 206 可 Range 续传，
# ghfast.top 在该网络下 TLS 握手失败）。GitHub hosted runner 直连即可。
# 覆盖方式：设 workflow 级 TRIVY_DOWNLOAD_BASE（单值）或环境变量 TRIVY_MIRRORS（空格分隔）。
DEFAULT_MIRRORS=(
  "https://gh-proxy.com/https://github.com/aquasecurity/trivy/releases/download"
  "https://ghfast.top/https://github.com/aquasecurity/trivy/releases/download"
  "https://github.com/aquasecurity/trivy/releases/download"
)

if [ -n "${TRIVY_MIRRORS:-}" ]; then
  # shellcheck disable=SC2206  # 需要按空格拆分
  MIRRORS=(${TRIVY_MIRRORS})
elif [ -n "${TRIVY_DOWNLOAD_BASE:-}" ]; then
  MIRRORS=("${TRIVY_DOWNLOAD_BASE}")
else
  MIRRORS=("${DEFAULT_MIRRORS[@]}")
fi

# 先取官方 checksums（多源），拿到期望 sha256 后才允许安装。
EXPECTED_SHA=""
for mirror in "${MIRRORS[@]}"; do
  if curl -fsSL --retry 2 --retry-delay 2 --retry-all-errors \
    --connect-timeout 10 --max-time 60 \
    -o "${WORK_DIR}/checksums.txt" \
    "${mirror}/${TAG}/trivy_${VERSION}_checksums.txt" 2>/dev/null; then
    candidate="$(awk -v f="${TARBALL}" '$2 == f {print $1}' "${WORK_DIR}/checksums.txt" | head -n1)"
    if [ "${#candidate}" -eq 64 ]; then
      EXPECTED_SHA="${candidate}"
      echo "==> 官方 sha256（${mirror}）: ${EXPECTED_SHA}"
      break
    fi
  fi
done

# 没有官方 checksums 就不装：扫描器二进制是供应链信任根，不能靠「体量像不像」来判。
if [ -z "${EXPECTED_SHA}" ]; then
  echo "::error::未能从任何源取到 trivy v${VERSION} 的官方 checksums，拒绝安装未经校验的二进制" >&2
  echo "已尝试的源：" >&2
  printf '  - %s\n' "${MIRRORS[@]}" >&2
  exit 1
fi

FAILURES=""
add_failure() { FAILURES="${FAILURES}  - $1"$'\n'; }

for mirror in "${MIRRORS[@]}"; do
  url="${mirror}/${TAG}/${TARBALL}"
  dest="${WORK_DIR}/${TARBALL}"
  echo "==> 尝试 ${url}"

  if ! curl -fSL --retry 3 --retry-delay 2 --retry-all-errors \
    --connect-timeout 15 --max-time 600 -C - -o "${dest}" "${url}"; then
    echo "warning: ${mirror} 下载失败，换下一个源" >&2
    add_failure "${mirror}: 下载失败"
    rm -f "${dest}"
    continue
  fi

  ACTUAL_SIZE="$(wc -c <"${dest}" | tr -d ' ')"
  ACTUAL_SHA="$(sha256sum "${dest}" | awk '{print $1}')"
  if [ "${ACTUAL_SHA}" != "${EXPECTED_SHA}" ]; then
    echo "warning: ${mirror} sha256 不符，丢弃" >&2
    add_failure "${mirror}: sha256 不符（实际 ${ACTUAL_SHA}）"
    rm -f "${dest}"
    continue
  fi
  echo "==> sha256 校验通过（${ACTUAL_SIZE} 字节）"

  EXTRACT_DIR="${WORK_DIR}/extract"
  rm -rf "${EXTRACT_DIR}"
  mkdir -p "${EXTRACT_DIR}"
  if ! tar -C "${EXTRACT_DIR}" -xzf "${dest}"; then
    echo "warning: ${mirror} 解压失败，换下一个源" >&2
    add_failure "${mirror}: 解压失败"
    rm -rf "${EXTRACT_DIR}" "${dest}"
    continue
  fi

  if [ ! -x "${EXTRACT_DIR}/trivy" ]; then
    echo "warning: ${mirror} 包内没有 trivy 可执行文件，换下一个源" >&2
    add_failure "${mirror}: 包结构异常（缺 trivy）"
    rm -rf "${EXTRACT_DIR}" "${dest}"
    continue
  fi

  # 先解到临时目录、成功后再替换目标目录，避免中断留下半个安装。
  STAGE_DIR="${WORK_DIR}/stage"
  rm -rf "${STAGE_DIR}"
  mkdir -p "${STAGE_DIR}"
  mv "${EXTRACT_DIR}/trivy" "${STAGE_DIR}/trivy"
  rm -rf "${TRIVY_ROOT}"
  mkdir -p "${TRIVY_ROOT}/bin"
  mv "${STAGE_DIR}/trivy" "${TRIVY_BIN}/trivy"
  chmod +x "${TRIVY_BIN}/trivy"

  if [ -n "${GITHUB_PATH:-}" ]; then
    echo "${TRIVY_BIN}" >>"${GITHUB_PATH}"
  fi
  export PATH="${TRIVY_BIN}:${PATH}"

  echo "==> 安装完成: $("${TRIVY_BIN}/trivy" --version | head -n1)"
  exit 0
done

echo "::error::所有源均失败，无法安装 trivy v${VERSION}" >&2
if [ -n "${FAILURES}" ]; then
  echo "各源失败原因：" >&2
  printf '%s' "${FAILURES}" >&2
fi
exit 1
