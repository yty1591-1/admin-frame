#!/usr/bin/env bash
# 生成本地开发用自签证书到 var/local-tunnel/，供 robot-tunnel 与模拟设备使用。
#
# 用法：bash deploy/compose/scripts/gen-dev-tunnel-certs.sh
#       FORCE_REGEN=1 ...  强制重签（会让已在跑的隧道失配，需重启 robot-tunnel）
#
# 产物：
#   ca.crt / ca.key          设备证书信任根（隧道用它校验客户端）
#   server.crt / server.key  隧道监听用的服务端证书（SAN 覆盖 localhost / 127.0.0.1）
#   client-device.crt/.key   模拟设备证书（冒烟脚本用它做 mTLS 登录）
#
# 与 prod 演练栈的 gen-mtls-certs.sh 刻意分开：
#   - prod 那套用于「服务间 mTLS」，每个进程一张 client 证书，身份取自 CN；
#   - 本地 config-api 走明文 HTTP，隧道只需要「设备侧」这一对证书，
#     平台 CA 与设备 CA 在语义上也是两回事（设备 CA 由产线签发）。
#
# Git Bash 注意：勿全局 export MSYS_NO_PATHCONV——否则 Windows openssl 打不开 /d/... 路径。
# 主体名用 -config 写入，避免 -subj "/CN=..." 被 MSYS 路径转换破坏。

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
OUT="${LOCAL_TUNNEL_CERTS_DIR:-$ROOT/var/local-tunnel}"

command -v openssl >/dev/null 2>&1 || { printf 'ERROR: 需要 openssl\n' >&2; exit 1; }

required=(
  ca.crt ca.key
  server.crt server.key
  client-device.crt client-device.key
)

mkdir -p "$OUT"

# 签名私钥单独补：它不参与信任链，缺了只需生成这一份，
# 不能因为「多了一个新产物」就整轮重签 CA——那会让已在跑的隧道失配。
if [[ ! -f "$OUT/signing-private-key.pem" ]]; then
  command -v openssl >/dev/null 2>&1 || { printf 'ERROR: 需要 openssl\n' >&2; exit 1; }
  # 机器人访问令牌的 ES256 签名私钥（PKCS#8 PEM）。
  #
  # 为什么本地也要生成：spec 里 `robotgateway.signing.private_key` 的
  # SecretRule 是 AutoGenerate=false，且 EnsureAutoSecrets 只在 prod-like
  # 环境强制播种——dev 下它永远不存在，biz-api 于是跳过令牌路由并让
  # /readyz 报 degraded。本地要联调 B 端机器人令牌，就得显式提供一个，
  # 由 install-wizard 以明文形式写进密钥子域。
  #
  # 仅本地自签用途；prod-like 由 EnsureAutoSecrets 播种占位值，上线前须
  # 轮换为 KMS/HSM 里的真实私钥。
  openssl genpkey -algorithm EC -pkeyopt ec_paramgen_curve:P-256 \
    -out "$OUT/signing-private-key.pem"
  chmod 600 "$OUT/signing-private-key.pem"
  printf 'OK: 已生成签名私钥 %s\n' "$OUT/signing-private-key.pem"
fi

have_all=1
for f in "${required[@]}"; do
  [[ -f "$OUT/$f" ]] || have_all=0
done

if [[ "${FORCE_REGEN:-0}" != "1" && "$have_all" -eq 1 ]]; then
  printf 'OK: 已存在 %s（FORCE_REGEN=1 可强制重生成）\n' "$OUT"
  exit 0
fi

write_req_cnf() {
  local path="$1"
  local cn="$2"
  cat >"$path" <<EOF
[req]
distinguished_name = dn
x509_extensions = v3
prompt = no

[dn]
CN = ${cn}

[v3]
basicConstraints = CA:FALSE
EOF
}

printf '生成本地隧道证书到 %s\n' "$OUT"

# CA：设备证书信任根。10 年足够本地开发，避免中途过期后一堆陈旧的
# "证书明明在却握手失败" 排查。
openssl genrsa -out "$OUT/ca.key" 2048
cat >"$OUT/ca.cnf" <<'EOF'
[req]
distinguished_name = dn
x509_extensions = v3_ca
prompt = no

[dn]
CN = admin-frame-local-device-ca

[v3_ca]
basicConstraints = critical,CA:TRUE
keyUsage = critical,keyCertSign,cRLSign
EOF
openssl req -x509 -new -nodes -key "$OUT/ca.key" -sha256 -days 3650 \
  -config "$OUT/ca.cnf" -out "$OUT/ca.crt"

# 服务端证书：隧道监听 9443。SAN 同时覆盖容器内服务名与宿主机回环——
# 宿主机上的冒烟脚本连 127.0.0.1:9443，容器间互联时用 robot-tunnel。
#
# 真机从局域网连宿主机 IP（如 172.16.120.57:9443）时，该 IP 必须也在 SAN 里，
# 否则设备侧 rustls 报 hostname mismatch。真机一般不配 /etc/hosts，不能靠
# server_name=robot-tunnel 绕过，故支持用 LOCAL_TUNNEL_SERVER_SAN_IPS 追加：
#   LOCAL_TUNNEL_SERVER_SAN_IPS="172.16.120.57" bash .../gen-dev-tunnel-certs.sh
SAN_EXTRA_IPS="${LOCAL_TUNNEL_SERVER_SAN_IPS:-}"
SAN_EXTRA=""
for ip in $SAN_EXTRA_IPS; do
  SAN_EXTRA="${SAN_EXTRA},IP:${ip}"
done

openssl genrsa -out "$OUT/server.key" 2048
write_req_cnf "$OUT/server.cnf" "robot-tunnel"
openssl req -new -key "$OUT/server.key" -config "$OUT/server.cnf" -out "$OUT/server.csr"
cat >"$OUT/server.ext" <<EOF
subjectAltName=DNS:localhost,DNS:robot-tunnel,IP:127.0.0.1${SAN_EXTRA}
extendedKeyUsage=serverAuth
EOF
openssl x509 -req -in "$OUT/server.csr" -CA "$OUT/ca.crt" -CAkey "$OUT/ca.key" -CAcreateserial \
  -out "$OUT/server.crt" -days 825 -sha256 -extfile "$OUT/server.ext"

# 模拟设备证书：隧道按证书指纹绑定设备，冒烟时先在管理面登记这张证书的
# SHA-256 指纹，再用它登录。CN 不参与身份判定（设备身份来自 robot_id + 指纹），
# 但保持可读便于排障。
openssl genrsa -out "$OUT/client-device.key" 2048
write_req_cnf "$OUT/client-device.cnf" "local-smoke-device"
openssl req -new -key "$OUT/client-device.key" -config "$OUT/client-device.cnf" \
  -out "$OUT/client-device.csr"
cat >"$OUT/client-device.ext" <<'EOF'
extendedKeyUsage=clientAuth
EOF
openssl x509 -req -in "$OUT/client-device.csr" -CA "$OUT/ca.crt" -CAkey "$OUT/ca.key" -CAcreateserial \
  -out "$OUT/client-device.crt" -days 825 -sha256 -extfile "$OUT/client-device.ext"

rm -f "$OUT"/*.csr "$OUT"/*.ext "$OUT"/*.cnf "$OUT"/ca.srl
chmod 600 "$OUT"/*.key 2>/dev/null || true

printf 'OK: CA=%s\n' "$(openssl x509 -in "$OUT/ca.crt" -noout -fingerprint -sha256 | sed 's/.*=//')"
printf 'OK: 设备证书指纹=%s\n' "$(openssl x509 -in "$OUT/client-device.crt" -noout -fingerprint -sha256 | sed 's/.*=//; s/://g' | tr 'A-F' 'a-f')"
