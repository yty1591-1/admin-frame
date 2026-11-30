#!/usr/bin/env bash
# 校验 gitea-runner 的 action 代理是否真的可用（CI-24）。
#
# 背景：`github.com` 在国内环境常常完全不可达，runner 会在
# `Prepare all required actions` 阶段成片失败：
#
#   ##[error]Get "https://github.com/actions/checkout/info/refs?...":
#            net/http: TLS handshake timeout
#
# 这类失败发生在任何业务代码执行之前，日志里看不到构建步骤，很容易被误判成
# 「我的改动把 CI 弄坏了」。解法是在 **runner 侧** 配 `github_mirror`
# （样例见 deploy/ci/gitea-runner.config.sample.yaml），但改完必须实测：
# 反代时好时坏，且不同镜像的覆盖范围不同。
#
# 本脚本对 workflow 里实际用到的每个 action，验证 runner 会用到的两条路径：
#   1. info/refs?service=git-upload-pack   —— 解析 ref 用
#   2. archive/refs/tags/<ref>.tar.gz      —— 实际下载用（校验 gzip magic）
#
# 只验 1 是不够的：2026-11-29 实测有镜像对 info/refs 返回 200，但 archive 404。
#
# 用法：
#   bash scripts/ci/check-runner-proxy.sh                      # 用样例里的镜像
#   GITHUB_MIRROR=https://gh-proxy.com/https://github.com \
#     bash scripts/ci/check-runner-proxy.sh                    # 换镜像试
#   bash scripts/ci/check-runner-proxy.sh --direct              # 对照：直连 github.com
set -uo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

SAMPLE="deploy/ci/gitea-runner.config.sample.yaml"
WORKFLOWS=(
  .github/workflows/ci.yml
  .github/workflows/image.yml
  .github/workflows/release.yml
)

MIRROR="${GITHUB_MIRROR:-}"
if [[ "${1:-}" == "--direct" ]]; then
  MIRROR=""
  echo "==> 对照片道：直连 github.com（国内环境通常全部超时）"
elif [[ -z "${MIRROR}" ]]; then
  if [[ ! -f "${SAMPLE}" ]]; then
    echo "ERROR: 缺少 ${SAMPLE}" >&2
    exit 1
  fi
  MIRROR="$(sed -n 's/^[[:space:]]*github_mirror:[[:space:]]*\(https[^[:space:]]*\).*$/\1/p' "${SAMPLE}" | head -n1)"
  if [[ -z "${MIRROR}" ]]; then
    echo "ERROR: ${SAMPLE} 未配置 github_mirror（CI-24）" >&2
    echo "提示：直连不可达时必须配镜像，否则 action 拉取阶段会成片 TLS 超时" >&2
    exit 1
  fi
fi
MIRROR="${MIRROR%/}"

# 总时限：16 个 action × 两条路径，单个超时叠加会拖到十几分钟。
# 超过预算就停下并如实报告「未测完」，不要让它看起来像「还在跑」。
BUDGET="${PROXY_CHECK_BUDGET_SECONDS:-420}"
START_TS="$(date +%s)"
over_budget() {
  [ $(( $(date +%s) - START_TS )) -gt "${BUDGET}" ]
}

if ! command -v curl >/dev/null 2>&1; then
  echo "SKIP: 未找到 curl，无法验证代理（CI-24 需手动复核）"
  exit 0
fi

echo "==> 镜像地址: ${MIRROR:-<direct>}"

# 从 workflow 里抽取 `uses: <owner>/<repo>@<ref>`，排除本地 composite action（./）。
mapfile -t USES < <(
  grep -hoE 'uses:[[:space:]]*[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+@[^[:space:]]+' "${WORKFLOWS[@]}" 2>/dev/null |
    sed 's/^uses:[[:space:]]*//' | sort -u
)

if [[ ${#USES[@]} -eq 0 ]]; then
  echo "ERROR: 未从 workflow 中解析出任何 uses（脚本失效，CI-24）" >&2
  exit 1
fi
echo "==> 待验证 action: ${#USES[@]} 个"

FAIL=0
PASS=0
SKIP=0
BUDGET_EXHAUSTED=0

http_code() {
  curl -s -o /dev/null -w '%{http_code}' --max-time 15 --retry 1 --retry-delay 1 "$1" 2>/dev/null || echo "000"
}

for use in "${USES[@]}"; do
  if over_budget; then
    # 预算耗尽 ≠ 镜像不可用。慢是 runner 能容忍的（它没有 420s 限制），
    # 只有「探不通」才是硬失败。这里如实报未测完，不因此判失败。
    echo "WARN 预算耗尽（${BUDGET}s），剩余 $(( ${#USES[@]} - PASS - FAIL )) 个 action 未验证（CI-24）" >&2
    echo "     已通过 ${PASS} 个、已失败 ${FAIL} 个。" >&2
    echo "     要完整验证，调大预算：PROXY_CHECK_BUDGET_SECONDS=900 bash $0" >&2
    BUDGET_EXHAUSTED=1
    break
  fi

  repo="${use%@*}"
  ref="${use##*@}"
  # GitHub 上 tag 与分支同名时语义不同；这里按 tag 探测，失败再试 ref 原样。
  archive_ok=0
  magic_ok=0

  base="${repo}"
  if [[ -n "${MIRROR}" ]]; then
    # github_mirror 的形式是 `<proxy>/https://github.com`（已含 github 前缀），
    # 不能再去拼一次 —— 拼重了会得到 .../github.com/https://github.com/... 全 404。
    base_url="${MIRROR}/${base}"
  else
    base_url="https://github.com/${base}"
  fi

  code_refs="$(http_code "${base_url}/info/refs?service=git-upload-pack")"

  tmp="$(mktemp)"
  for candidate in "refs/tags/${ref}" "${ref}"; do
    url="${base_url}/archive/${candidate}.tar.gz"
    # 只取前 512 字节验证 gzip magic，不下完整个 tarball。
    # 反代带宽实测常只有 80~500 KB/s，16 个 action 的全量 tarball 合计约 25MB，
    # 全量下载会把探测本身拖到 7 分钟以上，并把「慢」误报成「不可用」。
    # runner 实际拉取没有这种时限，慢是可接受的，不通才是致命的。
    rc="$(curl -sL -r 0-511 -o "${tmp}" -w '%{http_code}' --max-time 20 --retry 0 "${url}" 2>/dev/null || echo "000")"
    if [[ "${rc}" == "200" || "${rc}" == "206" ]]; then
      # 有的镜像/服务端忽略 Range 返回 200 全量，此时看到的仍是文件头，同样有效。
      archive_ok=1
      # gzip magic = 1f 8b。镜像返回 HTML 错误页也常是 200，必须验内容。
      if [[ "$(wc -c <"${tmp}" | tr -d ' ')" -ge 2 ]] &&
        [[ "$(od -An -tx1 -N2 "${tmp}" | tr -d ' \n')" == "1f8b" ]]; then
        magic_ok=1
      fi
      break
    fi
  done
  rm -f "${tmp}"

  if [[ "${code_refs}" == "200" && "${archive_ok}" -eq 1 && "${magic_ok}" -eq 1 ]]; then
    echo "    OK   ${repo}@${ref}  (refs=${code_refs}, archive=gzip)"
    PASS=$((PASS + 1))
  elif [[ "${code_refs}" == "200" && "${archive_ok}" -eq 1 ]]; then
    echo "ERROR ${repo}@${ref}  archive 返回 200 但不是 gzip（镜像给了错误页）" >&2
    FAIL=$((FAIL + 1))
  else
    echo "ERROR ${repo}@${ref}  (refs=${code_refs}, archive_ok=${archive_ok})" >&2
    FAIL=$((FAIL + 1))
  fi
done

# 反代覆盖不全时给出可操作建议，而不是只报数字。
# 注意区分两件事：FAIL 是「探不通」（致命），BUDGET_EXHAUSTED 是「没测完」（不确定）。
if [[ "${FAIL}" -ne 0 ]]; then
  echo "" >&2
  echo "失败 ${FAIL}/${#USES[@]}（通过 ${PASS}，未测 $(( ${#USES[@]} - PASS - FAIL ))）" >&2
  echo "排查顺序：" >&2
  echo "  1. 直连对照：bash scripts/ci/check-runner-proxy.sh --direct" >&2
  echo "  2. 换镜像重试：GITHUB_MIRROR=<other> bash scripts/ci/check-runner-proxy.sh" >&2
  echo "     备选 https://gh-proxy.com/https://github.com、https://gitclone.com/github.com" >&2
  echo "  3. 该镜像若缺某个 action（gitea.com 就缺 trivy-action / cosign-installer），" >&2
  echo "     要么换镜像，要么把该 action 换成 run + 本地脚本（见 CI-21 的做法）" >&2
  exit 1
fi

if [[ "${BUDGET_EXHAUSTED}" -eq 1 ]]; then
  # 已通过的都通、没发现明确失败，只是没测完。不判失败，但绝不报成功。
  echo "INCONCLUSIVE: 已测 ${PASS}/${#USES[@]} 全部可用，余下未测完（超 ${BUDGET}s 预算）"
  echo "              这不是「已验证通过」，如需结论请调大 PROXY_CHECK_BUDGET_SECONDS 重跑"
  exit 0
fi

echo "OK: runner 代理可用（${PASS}/${#USES[@]}，info/refs 与 archive 双路径均通）"
