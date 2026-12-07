#!/usr/bin/env bash
# Stage-0：只下载并启动 ros-gateway-bootstrap（机端引导器）。
#
# 职责边界（MUST）：
#   - 探测 arch/os → 下载对应 bootstrap 制品 → SHA-256（及可选 Ed25519）校验 → exec 引导器
#   - 把 Admin 签发的 bootstrap URL / 隧道与 CA 参数透传给引导器
#
# 禁止（MUST NOT）：
#   - 调用 /install/v1/{bootstrap,manifest,progress,redeem}
#   - 下载或安装 ros-gateway 主程序
#   - 生成设备证书或拷贝「成品设备证」（可拉取产线/联调 CA，供引导器本地签发）
#   - 将 token 写入磁盘、环境持久化文件或日志
#   - 默认开启 --skip-fetch / --insecure-skip-sig / --dry-run
#
# 文档：docs/guides/robot-stage0-install.md
# 机端契约：ros_gateway docs/milestones/install-bootstrap-plan.md

set -euo pipefail

umask 077

SCRIPT_NAME="robot-stage0-install"
BOOTSTRAP_BIN_PREFIX="ros-gateway-bootstrap"

log() { printf '%s: %s\n' "$SCRIPT_NAME" "$*" >&2; }
die() { log "error: $*"; exit 1; }

redact_url() {
  # 仅用于错误提示：去掉 query 中的 token，避免落入日志。
  local u="$1"
  printf '%s' "$u" | sed -E 's/([?&]token=)[^&]*/\1***/g'
}

need_cmd() {
  command -v "$1" >/dev/null 2>&1 || die "缺少命令: $1"
}

usage() {
  cat <<'EOF'
用法:
  curl -fsSL <platform>/robot/install.sh | sudo bash -s -- [选项]

必需:
  --bootstrap-url <url>          Admin 签发的一次性 URL（含 token）；或改用 --install-base + --token
  --tunnel-endpoint <host:port>  出站隧道
  --gateway-version <ver>        与制品 version 一致，如 0.1.0
  --artifact-base <url>          含 SHA256SUMS 与 bootstrap 二进制的目录
                                 （或环境变量 ROBOT_INSTALL_BOOTSTRAP_BASE_URL）

CA（二选一）:
  --factory-ca-base <url>        自动下载 ca.crt/ca.key 到 <install-root>/factory/
                                 缺省时由 artifact-base 推导为 <origin>/factory-ca
  或同时提供已存在的本地文件：
  --device-ca-cert / --device-ca-key / --platform-ca

可选:
  --install-root <dir>           默认 /etc/ros-gateway（传给引导器）
  --bin-dir <dir>                bootstrap 安装目录，默认 /usr/local/bin
  --tunnel-server-name <sni>
  --manifest-pubkey <path>       传给引导器（主程序制品验签）
  --bootstrap-pubkey <path>      Stage-0 验 bootstrap 的 Ed25519 公钥
                                 有 .sig 且未指定时，自动拉 <artifact-base>/ed25519.pub
  --artifact-out <path>          传给引导器
  --ros-distro / --ros-profile
  --allow-sha256-only            显式跳过 Ed25519（仅联调）

联调透传（默认关闭，须显式传入）:
  --skip-fetch
  --insecure-skip-sig
  --dry-run

  -h, --help
EOF
}

# ---------- 参数 ----------
BOOTSTRAP_URL=""
INSTALL_BASE=""
TOKEN=""
TUNNEL_ENDPOINT=""
TUNNEL_SERVER_NAME=""
DEVICE_CA_CERT=""
DEVICE_CA_KEY=""
PLATFORM_CA=""
FACTORY_CA_BASE="${ROBOT_INSTALL_FACTORY_CA_BASE:-}"
GATEWAY_VERSION=""
ARTIFACT_BASE="${ROBOT_INSTALL_BOOTSTRAP_BASE_URL:-}"
INSTALL_ROOT="/etc/ros-gateway"
BIN_DIR="/usr/local/bin"
MANIFEST_PUBKEY=""
BOOTSTRAP_PUBKEY="${ROBOT_INSTALL_BOOTSTRAP_PUBKEY:-}"
ARTIFACT_OUT=""
ROS_DISTRO="humble"
ROS_PROFILE="rk3588"
ALLOW_SHA256_ONLY=0
PASS_SKIP_FETCH=0
PASS_INSECURE_SKIP_SIG=0
PASS_DRY_RUN=0

while [[ $# -gt 0 ]]; do
  case "$1" in
    -h|--help) usage; exit 0 ;;
    --bootstrap-url) BOOTSTRAP_URL="${2:-}"; shift 2 ;;
    --install-base) INSTALL_BASE="${2:-}"; shift 2 ;;
    --token) TOKEN="${2:-}"; shift 2 ;;
    --tunnel-endpoint) TUNNEL_ENDPOINT="${2:-}"; shift 2 ;;
    --tunnel-server-name) TUNNEL_SERVER_NAME="${2:-}"; shift 2 ;;
    --device-ca-cert) DEVICE_CA_CERT="${2:-}"; shift 2 ;;
    --device-ca-key) DEVICE_CA_KEY="${2:-}"; shift 2 ;;
    --platform-ca) PLATFORM_CA="${2:-}"; shift 2 ;;
    --factory-ca-base) FACTORY_CA_BASE="${2:-}"; shift 2 ;;
    --gateway-version) GATEWAY_VERSION="${2:-}"; shift 2 ;;
    --artifact-base) ARTIFACT_BASE="${2:-}"; shift 2 ;;
    --install-root) INSTALL_ROOT="${2:-}"; shift 2 ;;
    --bin-dir) BIN_DIR="${2:-}"; shift 2 ;;
    --manifest-pubkey) MANIFEST_PUBKEY="${2:-}"; shift 2 ;;
    --bootstrap-pubkey) BOOTSTRAP_PUBKEY="${2:-}"; shift 2 ;;
    --artifact-out) ARTIFACT_OUT="${2:-}"; shift 2 ;;
    --ros-distro) ROS_DISTRO="${2:-}"; shift 2 ;;
    --ros-profile) ROS_PROFILE="${2:-}"; shift 2 ;;
    --allow-sha256-only) ALLOW_SHA256_ONLY=1; shift ;;
    --skip-fetch) PASS_SKIP_FETCH=1; shift ;;
    --insecure-skip-sig) PASS_INSECURE_SKIP_SIG=1; shift ;;
    --dry-run) PASS_DRY_RUN=1; shift ;;
    *) die "未知参数: $1（--help 查看用法）" ;;
  esac
done

[[ -n "$TUNNEL_ENDPOINT" ]] || die "缺少 --tunnel-endpoint"
[[ -n "$GATEWAY_VERSION" ]] || die "缺少 --gateway-version"
[[ -n "$ARTIFACT_BASE" ]] || die "缺少制品基址：--artifact-base 或 ROBOT_INSTALL_BOOTSTRAP_BASE_URL"

if [[ -z "$BOOTSTRAP_URL" ]]; then
  [[ -n "$INSTALL_BASE" && -n "$TOKEN" ]] || die "需要 --bootstrap-url，或同时提供 --install-base 与 --token"
fi

need_cmd curl
need_cmd install
need_cmd mktemp
need_cmd uname
need_cmd chmod
need_cmd mkdir

# ---------- arch / os（与机端 gw-install probe 一致）----------
normalize_arch() {
  case "$(uname -m)" in
    aarch64|arm64) printf 'arm64' ;;
    x86_64|amd64) printf 'amd64' ;;
    *) die "不支持的机器架构: $(uname -m)" ;;
  esac
}

normalize_os() {
  case "$(uname -s)" in
    Linux) printf 'linux' ;;
    Darwin) printf 'darwin' ;;
    *) die "不支持的操作系统: $(uname -s)" ;;
  esac
}

ARCH="$(normalize_arch)"
OS_NAME="$(normalize_os)"
ARTIFACT_NAME="${BOOTSTRAP_BIN_PREFIX}-${GATEWAY_VERSION}-${OS_NAME}-${ARCH}"
ARTIFACT_BASE="${ARTIFACT_BASE%/}"

log "arch=${ARCH} os=${OS_NAME} artifact=${ARTIFACT_NAME}"

# ---------- 下载到临时目录 ----------
TMP_DIR="$(mktemp -d "${TMPDIR:-/tmp}/${SCRIPT_NAME}.XXXXXX")"
cleanup() { rm -rf "$TMP_DIR"; }
trap cleanup EXIT

SUMS_URL="${ARTIFACT_BASE}/SHA256SUMS"
BIN_URL="${ARTIFACT_BASE}/${ARTIFACT_NAME}"
SIG_URL="${ARTIFACT_BASE}/${ARTIFACT_NAME}.sig"
SUMS_FILE="${TMP_DIR}/SHA256SUMS"
BIN_FILE="${TMP_DIR}/${ARTIFACT_NAME}"
SIG_FILE="${TMP_DIR}/${ARTIFACT_NAME}.sig"

download() {
  local url="$1" out="$2"
  # -f 失败非零；不跟 -S 的 body 以免噪声；不打印 URL 中可能含敏感查询的情况（制品 URL 通常无 token）
  if ! curl -fsSL --connect-timeout 15 --max-time 300 -o "$out" "$url"; then
    die "下载失败: ${url}"
  fi
  [[ -s "$out" ]] || die "下载为空: ${url}"
}

# artifact-base http://host:8765/0.1.0 → origin http://host:8765
artifact_origin() {
  local base="${ARTIFACT_BASE%/}"
  printf '%s' "${base%/*}"
}

# 若未提供可用的本地 CA，则从 factory-ca-base 拉到 <install-root>/factory/
ensure_factory_ca() {
  if [[ -n "$DEVICE_CA_CERT" && -f "$DEVICE_CA_CERT" &&
        -n "$DEVICE_CA_KEY" && -f "$DEVICE_CA_KEY" &&
        -n "$PLATFORM_CA" && -f "$PLATFORM_CA" ]]; then
    log "使用本地 CA：cert=${DEVICE_CA_CERT}"
    return 0
  fi

  if [[ -z "$FACTORY_CA_BASE" ]]; then
    FACTORY_CA_BASE="$(artifact_origin)/factory-ca"
  fi
  FACTORY_CA_BASE="${FACTORY_CA_BASE%/}"

  local factory_dir="${INSTALL_ROOT}/factory"
  log "拉取联调/产线 CA：${FACTORY_CA_BASE} → ${factory_dir}"
  mkdir -p "$factory_dir"
  download "${FACTORY_CA_BASE}/ca.crt" "${factory_dir}/ca.crt"
  download "${FACTORY_CA_BASE}/ca.key" "${factory_dir}/ca.key"
  chmod 644 "${factory_dir}/ca.crt"
  chmod 640 "${factory_dir}/ca.key"

  DEVICE_CA_CERT="${factory_dir}/ca.crt"
  DEVICE_CA_KEY="${factory_dir}/ca.key"
  PLATFORM_CA="${factory_dir}/ca.crt"
}

ensure_factory_ca
[[ -f "$DEVICE_CA_CERT" ]] || die "device CA 证书不可用: ${DEVICE_CA_CERT}"
[[ -f "$DEVICE_CA_KEY" ]] || die "device CA 私钥不可用: ${DEVICE_CA_KEY}"
[[ -f "$PLATFORM_CA" ]] || die "platform CA 不可用: ${PLATFORM_CA}"
[[ -f "$MANIFEST_PUBKEY" || -z "$MANIFEST_PUBKEY" ]] || die "manifest 公钥不存在: $MANIFEST_PUBKEY"

log "下载 SHA256SUMS"
download "$SUMS_URL" "$SUMS_FILE"

log "下载 ${ARTIFACT_NAME}"
download "$BIN_URL" "$BIN_FILE"

# ---------- SHA-256 ----------
sha256_file() {
  local f="$1"
  if command -v sha256sum >/dev/null 2>&1; then
    sha256sum "$f" | awk '{print $1}'
  elif command -v shasum >/dev/null 2>&1; then
    shasum -a 256 "$f" | awk '{print $1}'
  else
    die "缺少 sha256sum 或 shasum"
  fi
}

expected_sha="$(
  # GNU sha256sum 格式：hash 两空格 文件名；也容忍 hash 空白 文件名
  awk -v name="$ARTIFACT_NAME" '
    $2 == name || $2 == ("*" name) || $NF == name { print tolower($1); found=1; exit }
    END { if (!found) exit 1 }
  ' "$SUMS_FILE"
)" || die "SHA256SUMS 中无条目: ${ARTIFACT_NAME}"

actual_sha="$(sha256_file "$BIN_FILE")"
actual_sha="$(printf '%s' "$actual_sha" | tr 'A-F' 'a-f')"
[[ "$actual_sha" == "$expected_sha" ]] || die "SHA-256 不匹配（期望 ${expected_sha}，实际 ${actual_sha}）"
log "SHA-256 校验通过"

# ---------- Ed25519（有条件）----------
hex_to_bin() {
  local hex="$1" out="$2"
  if command -v xxd >/dev/null 2>&1; then
    printf '%s' "$hex" | xxd -r -p >"$out"
  elif command -v python3 >/dev/null 2>&1; then
    python3 - "$hex" "$out" <<'PY'
import sys, binascii, pathlib
pathlib.Path(sys.argv[2]).write_bytes(binascii.unhexlify(sys.argv[1].strip()))
PY
  else
    die "需要 xxd 或 python3 以解码签名/公钥"
  fi
}

load_pubkey_raw32() {
  # 输出 64 位小写 hex 到 stdout
  local path="$1"
  if grep -q "BEGIN PUBLIC KEY" "$path" 2>/dev/null; then
    need_cmd openssl
    # SPKI DER 末 32 字节为 Ed25519 裸公钥
    local der="${TMP_DIR}/pub.der"
    openssl pkey -pubin -in "$path" -outform DER -out "$der" 2>/dev/null \
      || openssl pkey -pubin -in "$path" -pubout -outform DER -out "$der"
    local hex
    if command -v xxd >/dev/null 2>&1; then
      hex="$(xxd -p -c 256 "$der" | tr -d '\n')"
    else
      hex="$(python3 -c 'import pathlib,sys;print(pathlib.Path(sys.argv[1]).read_bytes().hex())' "$der")"
    fi
    printf '%s' "${hex: -64}"
    return
  fi
  local raw
  raw="$(tr -d ' \n\r\t' <"$path")"
  if [[ "$raw" =~ ^[0-9a-fA-F]{64}$ ]]; then
    printf '%s' "$(printf '%s' "$raw" | tr 'A-F' 'a-f')"
    return
  fi
  # base64 裸 32 字节
  if command -v python3 >/dev/null 2>&1; then
    python3 - "$raw" <<'PY'
import sys, base64
b = base64.b64decode(sys.argv[1] + "==")
if len(b) > 32:
    b = b[-32:]
if len(b) != 32:
    raise SystemExit("pubkey length")
print(b.hex())
PY
    return
  fi
  die "无法解析 bootstrap 公钥（需要 32 字节 hex/base64 或 PEM）"
}

verify_ed25519() {
  local version="$1" sha="$2" sig_hex="$3" pub_hex="$4"
  local msg="${TMP_DIR}/sigmsg" sigbin="${TMP_DIR}/sig.bin" pubpem="${TMP_DIR}/ed25519-pub.pem"
  # 载荷与机端 RG-DD-5 一致：{version}\n{sha256}\n
  printf '%s\n%s\n' "$version" "$sha" >"$msg"
  hex_to_bin "$sig_hex" "$sigbin"
  [[ "$(wc -c <"$sigbin" | tr -d ' ')" == "64" ]] || die "Ed25519 签名须为 64 字节"

  if command -v python3 >/dev/null 2>&1; then
    if python3 - "$pub_hex" "$msg" "$sigbin" <<'PY'
import sys, pathlib
pub = bytes.fromhex(sys.argv[1])
msg = pathlib.Path(sys.argv[2]).read_bytes()
sig = pathlib.Path(sys.argv[3]).read_bytes()
# 优先 cryptography；其次 PyNaCl；都没有则退出 2 交给 openssl
try:
    from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PublicKey
    Ed25519PublicKey.from_public_bytes(pub).verify(sig, msg)
    raise SystemExit(0)
except ImportError:
    pass
try:
    import nacl.signing  # type: ignore
    nacl.signing.VerifyKey(pub).verify(msg, sig)
    raise SystemExit(0)
except Exception:
    raise SystemExit(2)
PY
    then
      return 0
    fi
  fi

  need_cmd openssl
  # 构造 Ed25519 SubjectPublicKeyInfo DER → PEM
  local der="${TMP_DIR}/pub.spki"
  {
    printf '\x30\x2a\x30\x05\x06\x03\x2b\x65\x70\x03\x21\x00'
    hex_to_bin "$pub_hex" "${TMP_DIR}/pub.raw"
    cat "${TMP_DIR}/pub.raw"
  } >"$der"
  openssl pkey -pubin -inform DER -in "$der" -out "$pubpem" >/dev/null
  openssl pkeyutl -verify -pubin -inkey "$pubpem" -rawin -in "$msg" -sigfile "$sigbin" >/dev/null \
    || die "Ed25519 验签失败"
}

HAVE_SIG=0
if curl -fsSL --connect-timeout 10 --max-time 60 -o "$SIG_FILE" "$SIG_URL" 2>/dev/null && [[ -s "$SIG_FILE" ]]; then
  HAVE_SIG=1
fi

ensure_bootstrap_pubkey() {
  if [[ -n "$BOOTSTRAP_PUBKEY" ]]; then
    [[ -f "$BOOTSTRAP_PUBKEY" ]] || die "bootstrap 公钥不存在: $BOOTSTRAP_PUBKEY"
    return 0
  fi
  local pub_url="${ARTIFACT_BASE}/ed25519.pub"
  local pub_file="${TMP_DIR}/ed25519.pub"
  log "拉取 bootstrap 公钥：${pub_url}"
  download "$pub_url" "$pub_file"
  BOOTSTRAP_PUBKEY="$pub_file"
}

if [[ "$ALLOW_SHA256_ONLY" -eq 1 ]]; then
  log "已显式 --allow-sha256-only：跳过 Ed25519"
elif [[ "$HAVE_SIG" -eq 1 || -n "$BOOTSTRAP_PUBKEY" ]]; then
  [[ "$HAVE_SIG" -eq 1 ]] || die "已提供公钥但制品目录缺少 ${ARTIFACT_NAME}.sig"
  ensure_bootstrap_pubkey
  sig_raw="$(tr -d ' \n\r\t' <"$SIG_FILE")"
  if [[ "$sig_raw" =~ ^[0-9a-fA-F]{128}$ ]]; then
    sig_hex="$(printf '%s' "$sig_raw" | tr 'A-F' 'a-f')"
  elif command -v python3 >/dev/null 2>&1; then
    sig_hex="$(python3 -c 'import sys,base64;print(base64.b64decode(sys.argv[1]+"==").hex())' "$sig_raw")"
  else
    die "签名文件须为 128 hex 或 base64"
  fi
  pub_hex="$(load_pubkey_raw32 "$BOOTSTRAP_PUBKEY")"
  verify_ed25519 "$GATEWAY_VERSION" "$expected_sha" "$sig_hex" "$pub_hex"
  log "Ed25519 验签通过"
else
  log "未提供 .sig/公钥：仅做 SHA-256（生产请发布 .sig 与 ed25519.pub）"
fi

# ---------- 安装并 exec ----------
mkdir -p "$BIN_DIR"
TARGET="${BIN_DIR}/${BOOTSTRAP_BIN_PREFIX}"
# 先写临时目标再 install，避免半截可执行文件
install -m 0755 "$BIN_FILE" "$TARGET"
log "已安装 ${TARGET}"

# 组装引导器 argv（token 仅出现在参数中，不写文件、不 log）
EXEC_ARGS=(
  --tunnel-endpoint "$TUNNEL_ENDPOINT"
  --device-ca-cert "$DEVICE_CA_CERT"
  --device-ca-key "$DEVICE_CA_KEY"
  --platform-ca "$PLATFORM_CA"
  --install-root "$INSTALL_ROOT"
  --gateway-version "$GATEWAY_VERSION"
  --ros-distro "$ROS_DISTRO"
  --ros-profile "$ROS_PROFILE"
)

if [[ -n "$BOOTSTRAP_URL" ]]; then
  EXEC_ARGS+=(--url "$BOOTSTRAP_URL")
else
  EXEC_ARGS+=(--install-base "$INSTALL_BASE" --token "$TOKEN")
fi
[[ -n "$TUNNEL_SERVER_NAME" ]] && EXEC_ARGS+=(--tunnel-server-name "$TUNNEL_SERVER_NAME")
[[ -n "$MANIFEST_PUBKEY" ]] && EXEC_ARGS+=(--manifest-pubkey "$MANIFEST_PUBKEY")
[[ -n "$BIN_DIR" ]] && EXEC_ARGS+=(--bin-dir "$BIN_DIR")
[[ -n "$ARTIFACT_OUT" ]] && EXEC_ARGS+=(--artifact-out "$ARTIFACT_OUT")
[[ "$PASS_SKIP_FETCH" -eq 1 ]] && EXEC_ARGS+=(--skip-fetch)
[[ "$PASS_INSECURE_SKIP_SIG" -eq 1 ]] && EXEC_ARGS+=(--insecure-skip-sig)
[[ "$PASS_DRY_RUN" -eq 1 ]] && EXEC_ARGS+=(--dry-run)

log "exec ${BOOTSTRAP_BIN_PREFIX}（后续日志来自引导器；本脚本不请求 /install/v1/*）"
# 取消 cleanup trap：临时目录可删；exec 后不再回到本 shell
trap - EXIT
cleanup || true

exec "$TARGET" "${EXEC_ARGS[@]}"
