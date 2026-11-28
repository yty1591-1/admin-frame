#!/usr/bin/env bash
# 多源重试安装 Node 工具链（CI-20）。
#
# 背景：actions/setup-node 没有 `mirror` 输入（2026-11-28 Gitea run #27 日志里
# `mirror: ${{ env.NODE_MIRROR || '' }}` 被原样回显且未求值），下载始终走
# github.com/actions/node-versions/releases。自建 runner 到该地址会反复 `aborted`：
#   - openapi-docs：3 次 aborted 后 `Unable to find Node version '20'`，job 失败
#   - frontend：2 次 aborted 后第 3 次成功，单这一步耗掉约 3 分钟
# 因此改为在 setup-node 失败时由本脚本从镜像下载并校验，GitHub 上不会被触发。
#
# 用法: bash scripts/ci/install-node-toolchain.sh [版本]
#   版本缺省读 frontend/.node-version
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

VERSION="${1:-}"
if [ -z "${VERSION}" ]; then
  VERSION_FILE="${ROOT}/frontend/.node-version"
  if [ ! -f "${VERSION_FILE}" ]; then
    echo "error: 未传版本且找不到 ${VERSION_FILE}" >&2
    exit 1
  fi
  VERSION="$(tr -d '[:space:]' <"${VERSION_FILE}")"
fi
VERSION="${VERSION#v}"

WORK_DIR="$(mktemp -d)"
cleanup() { rm -rf "${WORK_DIR}"; }
trap cleanup EXIT INT TERM

# 允许传主版本号（如 "20"）：镜像上没有 `v20/` 目录，直接拼 URL 会 404。
# 这种情况先用官方 index.json 解析成完整版本号（取该主版本下的最新发布）。
if ! printf '%s' "${VERSION}" | grep -Eq '^[0-9]+\.[0-9]+\.[0-9]+$'; then
  RESOLVED=""
  for index_url in \
    "https://npmmirror.com/mirrors/node/index.json" \
    "https://nodejs.org/dist/index.json"; do
    if ! curl -fsSL --connect-timeout 8 --max-time 30 -o "${WORK_DIR}/index.json" "${index_url}" 2>/dev/null; then
      continue
    fi
    RESOLVED="$(python3 - "${WORK_DIR}/index.json" "${VERSION}" <<'PY' 2>/dev/null || true
import json, re, sys

path, want = sys.argv[1], sys.argv[2]
try:
    with open(path, encoding="utf-8") as fh:
        releases = json.load(fh)
except Exception:
    sys.exit(0)

pattern = re.compile(r"^" + re.escape(want) + r"\.\d+\.\d+$")
best = None
for item in releases:
    version = str(item.get("version", "")).lstrip("v")
    if not pattern.match(version):
        continue
    key = tuple(int(part) for part in version.split("."))
    if best is None or key > best[0]:
        best = (key, version)
if best:
    print(best[1])
PY
)"
    if [ -n "${RESOLVED}" ]; then
      break
    fi
  done
  if [ -z "${RESOLVED}" ]; then
    echo "error: 无法把 '${VERSION}' 解析为完整 Node 版本（index.json 不可用或无匹配）" >&2
    exit 1
  fi
  echo "==> 版本解析: '${VERSION}' -> '${RESOLVED}'"
  VERSION="${RESOLVED}"
fi

case "$(uname -m)" in
  x86_64 | amd64) ARCH=x64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *)
    echo "error: 不支持的架构 $(uname -m)" >&2
    exit 1
    ;;
esac

STEM="node-v${VERSION}-linux-${ARCH}"
TARBALL="${STEM}.tar.xz"
# 装到独立目录而不是 /usr/local：act runner 执行每个 action 都用 PATH 里的 node
# （日志里是 `docker exec cmd=[node ... /var/run/act/actions/.../dist/index.js]`），
# 覆盖 /usr/local/bin/node 会影响 harness 自身。这里只通过 GITHUB_PATH 前置。
NODE_ROOT="${NODE_INSTALL_ROOT:-/opt/node-toolchain}"
NODE_BIN="${NODE_ROOT}/bin"

if [ -x "${NODE_BIN}/node" ]; then
  if "${NODE_BIN}/node" --version 2>/dev/null | grep -qx "v${VERSION}"; then
    echo "==> node v${VERSION} 已存在于 ${NODE_ROOT}，跳过安装"
    if [ -n "${GITHUB_PATH:-}" ]; then
      echo "${NODE_BIN}" >>"${GITHUB_PATH}"
    fi
    exit 0
  fi
fi

echo "==> 目标: node v${VERSION} linux/${ARCH}"

MIRRORS=(
  "https://npmmirror.com/mirrors/node"
  "https://mirrors.tuna.tsinghua.edu.cn/nodejs-release"
  "https://mirrors.ustc.edu.cn/node"
  "https://nodejs.org/dist"
)

EXPECTED_SHA=""
for mirror in "${MIRRORS[@]}"; do
  if curl -fsSL --connect-timeout 8 --max-time 30 \
    -o "${WORK_DIR}/SHASUMS256.txt" "${mirror}/v${VERSION}/SHASUMS256.txt" 2>/dev/null; then
    candidate="$(awk -v f="${TARBALL}" '$2 == f {print $1}' "${WORK_DIR}/SHASUMS256.txt" | head -n1)"
    if [ "${#candidate}" -eq 64 ]; then
      EXPECTED_SHA="${candidate}"
      echo "==> 官方 sha256（${mirror}）: ${EXPECTED_SHA}"
      break
    fi
  fi
done

if [ -z "${EXPECTED_SHA}" ]; then
  echo "warning: 未能取到官方 sha256，退化为体量下限校验（>10MB）" >&2
fi

FAILURES=""
add_failure() { FAILURES="${FAILURES}  - $1"$'\n'; }

for mirror in "${MIRRORS[@]}"; do
  url="${mirror}/v${VERSION}/${TARBALL}"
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
  if [ -n "${EXPECTED_SHA}" ]; then
    ACTUAL_SHA="$(sha256sum "${dest}" | awk '{print $1}')"
    if [ "${ACTUAL_SHA}" != "${EXPECTED_SHA}" ]; then
      echo "warning: ${mirror} sha256 不符，丢弃" >&2
      add_failure "${mirror}: sha256 不符（实际 ${ACTUAL_SHA}）"
      rm -f "${dest}"
      continue
    fi
    echo "==> sha256 校验通过（${ACTUAL_SIZE} 字节）"
  elif [ "${ACTUAL_SIZE}" -lt 10000000 ]; then
    echo "warning: ${mirror} 体量异常，丢弃" >&2
    add_failure "${mirror}: 体量异常（${ACTUAL_SIZE} 字节）"
    rm -f "${dest}"
    continue
  fi

  echo "==> 安装到 ${NODE_ROOT}"
  EXTRACT_DIR="${WORK_DIR}/extract"
  rm -rf "${EXTRACT_DIR}"
  mkdir -p "${EXTRACT_DIR}"
  if ! tar -C "${EXTRACT_DIR}" -xJf "${dest}"; then
    echo "warning: ${mirror} 解压失败，换下一个源" >&2
    add_failure "${mirror}: 解压失败"
    rm -rf "${EXTRACT_DIR}" "${dest}"
    continue
  fi

  # 先解到临时目录、成功后再替换目标目录，避免解压中断留下半个工具链
  # （半个安装会让后续 step 报出与真实原因无关的错误）。
  STAGE_DIR="${WORK_DIR}/stage"
  rm -rf "${STAGE_DIR}"
  mv "${EXTRACT_DIR}/${STEM}" "${STAGE_DIR}"
  rm -rf "${NODE_ROOT}"
  mkdir -p "$(dirname "${NODE_ROOT}")"
  mv "${STAGE_DIR}" "${NODE_ROOT}"

  if [ -n "${GITHUB_PATH:-}" ]; then
    echo "${NODE_BIN}" >>"${GITHUB_PATH}"
  fi
  export PATH="${NODE_BIN}:${PATH}"

  echo "==> 安装完成: $("${NODE_BIN}/node" --version)"
  exit 0
done

echo "::error::所有镜像均失败，无法安装 node v${VERSION}" >&2
if [ -n "${FAILURES}" ]; then
  echo "各源失败原因：" >&2
  printf '%s' "${FAILURES}" >&2
fi
exit 1
