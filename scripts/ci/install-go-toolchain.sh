#!/usr/bin/env bash
# 多源重试安装 Go 工具链（CI-19）。
#
# 背景（2026-11-27 Gitea 实测）：
#   setup-go@v7 通过 `go-download-base-url` 走单一镜像，该链路会随机中断：
#   `Acquiring go1.26.11 from <mirror>` 后 26s / 45s 报 `aborted`，重试 3 次后
#   整个 step 失败。失败 job 在多次 run 之间随机分布（run #3887 只有 integration
#   失败，run #3882 有 fmt/mod/lint/arch/openapi 五个失败），与并发数无关，
#   说明不是带宽争用，而是单一出口的偶发断流。
#
# 做法：
#   1. 取权威 sha256（dl.google.com 的 `.sha256` 旁挂文件，几百字节；失败再退回
#      官方 `?mode=json` 索引，只取 latest 约 22KB，不用 `include=all` 的 2.2MB）；
#   2. 依次尝试多个国内镜像下载压缩包，`-C -` 支持断点续传；
#   3. 校验 sha256 与大小，不符则丢弃换下一个源；
#   4. 校验通过后解到临时目录再原子替换 GOROOT，避免半个 GOROOT；
#   5. 全部失败才退出非 0，并把每个源的失败原因打到日志。
#
# 与 setup-go 的关系：本脚本用于 `setup-go` 失败后的兜底，不替代它。
# setup-go 成功时本脚本不执行（见 ci.yml 的 if 条件），GitHub hosted runner
# 行为完全不变。
#
# 用法: bash scripts/ci/install-go-toolchain.sh [version]
#   version 省略时从 go.mod 的 go 指令读取（形如 `1.26.11`，不含 go 前缀）。
#   本地验证可设 GO_INSTALL_ROOT 指向临时目录，避免破坏宿主已有 Go。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"

VERSION="${1:-}"
if [ -z "${VERSION}" ]; then
  VERSION="$(awk '/^go /{print $2; exit}' "${ROOT}/go.mod")"
fi
if [ -z "${VERSION}" ]; then
  echo "error: 无法确定 Go 版本（go.mod 无 go 指令，且未传参）" >&2
  exit 1
fi
VERSION="${VERSION#go}"

case "$(uname -m)" in
  x86_64 | amd64) ARCH=amd64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *)
    echo "error: 不支持的架构 $(uname -m)" >&2
    exit 1
    ;;
esac
OS=linux
FILENAME="go${VERSION}.${OS}-${ARCH}.tar.gz"

# 安装根目录：CI 固定 /usr/local（GITHUB_PATH 写入 /usr/local/go/bin）。
GO_ROOT="${GO_INSTALL_ROOT:-/usr/local}"
GO_BIN="${GO_ROOT}/go/bin"

# 已装且版本匹配则复用（runner 复用容器时可命中，省掉 64MB 下载）。
if [ -x "${GO_BIN}/go" ]; then
  if "${GO_BIN}/go" version 2>/dev/null | grep -q "go${VERSION}\b"; then
    echo "==> go${VERSION} 已存在于 ${GO_ROOT}/go，跳过安装"
    "${GO_BIN}/go" version
    if [ -n "${GITHUB_PATH:-}" ]; then
      echo "${GO_BIN}" >>"${GITHUB_PATH}"
      # 与首次安装分支保持一致：go install 的产物在 GOPATH/bin，需显式加入 PATH。
      echo "$("${GO_BIN}/go" env GOPATH)/bin" >>"${GITHUB_PATH}"
    fi
    exit 0
  fi
fi

echo "==> 目标: go${VERSION} ${OS}/${ARCH}"

WORK_DIR="$(mktemp -d)"
cleanup() { rm -rf "${WORK_DIR}"; }
trap cleanup EXIT INT TERM

# ---- 下载工具 ----
# CI 镜像/before_script 偶发未装上 curl 时，脚本会把「command not found」误报成镜像失败。
# 这里先确保 curl 或 wget 可用；优先 curl（支持 -C 断点续传与 retry）。
ensure_downloader() {
  if command -v curl >/dev/null 2>&1; then
    DOWNLOAD_TOOL=curl
    return 0
  fi
  if command -v wget >/dev/null 2>&1; then
    DOWNLOAD_TOOL=wget
    return 0
  fi

  echo "warning: curl/wget 均未找到，尝试通过包管理器安装 curl" >&2
  if command -v apt-get >/dev/null 2>&1; then
    export DEBIAN_FRONTEND=noninteractive
    apt-get update -qq || true
    apt-get install -y -qq curl ca-certificates >/dev/null || true
  elif command -v apk >/dev/null 2>&1; then
    apk add --no-cache curl ca-certificates >/dev/null || true
  elif command -v dnf >/dev/null 2>&1; then
    dnf install -y curl ca-certificates >/dev/null || true
  elif command -v yum >/dev/null 2>&1; then
    yum install -y curl ca-certificates >/dev/null || true
  fi

  if command -v curl >/dev/null 2>&1; then
    DOWNLOAD_TOOL=curl
    return 0
  fi
  if command -v wget >/dev/null 2>&1; then
    DOWNLOAD_TOOL=wget
    return 0
  fi

  echo "::error::缺少 curl/wget，无法下载 Go 工具链。请在 CI before_script 安装 curl。" >&2
  exit 1
}

# 小文件拉取（sha256 / JSON）：失败返回非 0，不退出脚本。
http_get() {
  local url="$1" dest="$2"
  if [ "${DOWNLOAD_TOOL}" = curl ]; then
    curl -fsSL --connect-timeout 8 --max-time 25 -o "${dest}" "${url}"
  else
    wget -q --timeout=25 -O "${dest}" "${url}"
  fi
}

# 大文件下载：curl 优先（断点续传 + retry）；wget 作兜底。
http_download() {
  local url="$1" dest="$2"
  if [ "${DOWNLOAD_TOOL}" = curl ]; then
    curl -fSL --retry 3 --retry-delay 2 --retry-all-errors \
      --connect-timeout 15 --max-time 600 -C - -o "${dest}" "${url}"
  else
    wget --tries=3 --timeout=15 --read-timeout=600 -O "${dest}" "${url}"
  fi
}

ensure_downloader
echo "==> 下载工具: ${DOWNLOAD_TOOL} ($(command -v "${DOWNLOAD_TOOL}"))"

# ---- 取权威 sha256 ----
# 首选 dl.google.com 的旁挂 .sha256（约 64 字节，不受 2.2MB 索引拖累）。
# 2026-11-27 实测：该地址直连 200，内容与官方 JSON 索引中的 sha256 完全一致。
EXPECTED_SHA=""
for sha_url in \
  "https://dl.google.com/go/${FILENAME}.sha256" \
  "https://golang.google.cn/dl/${FILENAME}.sha256"; do
  if http_get "${sha_url}" "${WORK_DIR}/sha.txt" 2>/dev/null; then
    candidate="$(tr -d '[:space:]' <"${WORK_DIR}/sha.txt")"
    # sha256 一定是 64 位十六进制；长度不对说明拿到的是错误页面（镜像 404 页）。
    if [ "${#candidate}" -eq 64 ]; then
      EXPECTED_SHA="${candidate}"
      echo "==> 官方 sha256: ${EXPECTED_SHA}"
      break
    fi
  fi
done

# 兜底：官方 JSON 索引。务必用不带 include=all 的 URL —— 带 include=all 是
# 2.2MB，实测 25s 都下不完；不带时只有 22KB，秒回。
if [ -z "${EXPECTED_SHA}" ] && command -v python3 >/dev/null 2>&1; then
  for meta_url in "https://golang.google.cn/dl/?mode=json" "https://go.dev/dl/?mode=json"; do
    if http_get "${meta_url}" "${WORK_DIR}/meta.json" 2>/dev/null; then
      cat >"${WORK_DIR}/parse.py" <<'PY'
import json, sys
path, version, filename = sys.argv[1], sys.argv[2], sys.argv[3]
try:
    with open(path, encoding="utf-8") as fh:
        data = json.load(fh)
except Exception:
    sys.exit(0)
for rel in data:
    if rel.get("version") != version:
        continue
    for item in rel.get("files", []):
        if item.get("filename") == filename:
            print(item.get("sha256", ""))
            sys.exit(0)
PY
      candidate="$(python3 "${WORK_DIR}/parse.py" "${WORK_DIR}/meta.json" "go${VERSION}" "${FILENAME}" 2>/dev/null || true)"
      if [ "${#candidate}" -eq 64 ]; then
        EXPECTED_SHA="${candidate}"
        echo "==> 官方 sha256（JSON 索引）: ${EXPECTED_SHA}"
        break
      fi
    fi
  done
fi

if [ -z "${EXPECTED_SHA}" ]; then
  echo "warning: 未能取到官方 sha256，退化为体量下限校验（>50MB）" >&2
fi

# ---- 多源下载 ----
# 顺序按 2026-11-27 本机前 1MB 测速排列（nju 4.0MB/s > ustc 1.3 > aliyun 0.9 >
# golang.google.cn 0.6）。runner 出口不同，顺序不代表最优，多源重试才是关键。
MIRRORS=(
  "https://mirrors.nju.edu.cn/golang"
  "https://mirrors.ustc.edu.cn/golang"
  "https://mirrors.aliyun.com/golang"
  "https://golang.google.cn/dl"
)

# 失败原因按行累积，最后原样打到 stderr。
FAILURES=""
add_failure() {
  FAILURES="${FAILURES}  - $1"$'\n'
}

for mirror in "${MIRRORS[@]}"; do
  url="${mirror}/${FILENAME}"
  dest="${WORK_DIR}/${FILENAME}"
  echo "==> 尝试 ${url}"

  # curl：--retry* 处理瞬时断流；--max-time 600 防止挂死；-C - 续传。
  # wget：无等价断点续传时整包重试。
  if ! http_download "${url}" "${dest}"; then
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
  elif [ "${ACTUAL_SIZE}" -lt 50000000 ]; then
    # 无权威校验和时用工学下限兜底：Go 压缩包远大于 50MB。
    echo "warning: ${mirror} 体量异常，丢弃" >&2
    add_failure "${mirror}: 体量异常（${ACTUAL_SIZE} 字节）"
    rm -f "${dest}"
    continue
  fi

  # 先解到临时目录再原子替换，避免解压中断留下残缺 GOROOT。
  echo "==> 解压到 ${GO_ROOT}/go"
  EXTRACT_DIR="${WORK_DIR}/extract"
  rm -rf "${EXTRACT_DIR}"
  mkdir -p "${EXTRACT_DIR}"
  if ! tar -C "${EXTRACT_DIR}" -xzf "${dest}"; then
    echo "warning: ${mirror} 解压失败，换下一个源" >&2
    add_failure "${mirror}: 解压失败"
    rm -rf "${EXTRACT_DIR}" "${dest}"
    continue
  fi

         mkdir -p "${GO_ROOT}"
         rm -rf "${GO_ROOT}/go"
         mv "${EXTRACT_DIR}/go" "${GO_ROOT}/go"

         if [ -n "${GITHUB_PATH:-}" ]; then
           echo "${GO_BIN}" >>"${GITHUB_PATH}"
           # go install 的产物落在 GOPATH/bin，该目录不在默认 PATH 里。
           # setup-go 的 cache 步骤会顺带处理，本地脚本必须自己补——
           # 否则 `go install ... goimports` 之后 `goimports` 报 command not found
           # （2026-11-28 run #31 的 fmt job 即如此，exit 127）。
           GOBIN_DEFAULT="$("${GO_BIN}/go" env GOPATH)/bin"
           echo "${GOBIN_DEFAULT}" >>"${GITHUB_PATH}"
         fi
         export PATH="${GO_BIN}:${PATH}"

  echo "==> 安装完成: $("${GO_BIN}/go" version)"
  exit 0
done

echo "::error::所有镜像均失败，无法安装 go${VERSION}" >&2
if [ -n "${FAILURES}" ]; then
  echo "各源失败原因：" >&2
  printf '%s' "${FAILURES}" >&2
fi
exit 1
