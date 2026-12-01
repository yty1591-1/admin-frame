#!/usr/bin/env bash
# 生成本机 prod 演练用自签 CA / server / 各进程 client 证书到 var/prod-mtls/。
#
# 用法：bash deploy/compose/prod/gen-mtls-certs.sh
# mTLS=require 时服务身份取自客户端证书（URI SAN > DNS > CN），
# 因此每个进程必须有独立证书，CN 与 CONFIG_SERVICE_IDENTITY / grant 白名单一致。
#
# Git Bash 注意：勿全局 export MSYS_NO_PATHCONV——否则 Windows openssl 打不开 /d/... 路径。
# 主体名用 -config 写入，避免 -subj "/CN=..." 被 MSYS 路径转换破坏。

set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../../.." && pwd)"
OUT="${PROD_MTLS_DIR:-$ROOT/var/prod-mtls}"
mkdir -p "$OUT"

# robot-tunnel 需要 client 证书去连 config-api（拉配置与设备 CA 密钥）；
# 它对设备侧的监听复用 server.crt（SAN 覆盖 localhost/127.0.0.1，演练时
# 宿主机模拟设备直连 127.0.0.1:9443 可通过校验）。生产应给设备侧单独签发。
ROLES=(config-api admin-api biz-api c-api worker robot-tunnel)

need_regen=0
missing_roles=()
if [[ "${FORCE_REGEN:-0}" == "1" ]]; then
  need_regen=1
elif [[ ! -f "$OUT/ca.crt" || ! -f "$OUT/server.crt" || ! -f "$OUT/ca.key" ]]; then
  need_regen=1
else
  for role in "${ROLES[@]}"; do
    if [[ ! -f "$OUT/client-${role}.crt" || ! -f "$OUT/client-${role}.key" ]]; then
      missing_roles+=("$role")
    fi
  done
fi

if [[ "$need_regen" -eq 0 && "${#missing_roles[@]}" -eq 0 ]]; then
  printf 'OK: 已存在 %s（FORCE_REGEN=1 可强制重生成；重生成后须重启应用栈）\n' "$OUT"
  exit 0
fi


command -v openssl >/dev/null 2>&1 || { printf 'ERROR: 需要 openssl\n' >&2; exit 1; }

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

# 只补缺失角色：用现有 CA 签发，不重签 CA。
# 重签 CA 会让所有已运行进程的证书失配（服务间 mTLS 全部失效），
# 为了新增一个身份而轮换信任根不值得；确需轮换时用 FORCE_REGEN=1。
if [[ "$need_regen" -eq 0 ]]; then
  printf '补签缺失角色：%s（沿用现有 CA）\n' "${missing_roles[*]}"
  command -v openssl >/dev/null 2>&1 || { printf 'ERROR: 需要 openssl\n' >&2; exit 1; }
  for role in "${missing_roles[@]}"; do
    openssl genrsa -out "$OUT/client-${role}.key" 2048
    write_req_cnf "$OUT/client-${role}.cnf" "$role"
    openssl req -new -key "$OUT/client-${role}.key" -config "$OUT/client-${role}.cnf" \
      -out "$OUT/client-${role}.csr"
    cat >"$OUT/client-${role}.ext" <<'EOF'
extendedKeyUsage=clientAuth
EOF
    openssl x509 -req -in "$OUT/client-${role}.csr" -CA "$OUT/ca.crt" -CAkey "$OUT/ca.key" \
      -CAcreateserial -out "$OUT/client-${role}.crt" -days 825 -sha256 \
      -extfile "$OUT/client-${role}.ext"
    rm -f "$OUT/client-${role}.csr" "$OUT/client-${role}.ext" "$OUT/client-${role}.cnf"
  done
  chmod 600 "$OUT"/*.key 2>/dev/null || true
  printf 'OK: 已补签 %s 到 %s（CA 未变，无需重启其他进程）\n' "${missing_roles[*]}" "$OUT"
  exit 0
fi

openssl genrsa -out "$OUT/ca.key" 2048
cat >"$OUT/ca.cnf" <<'EOF'
[req]
distinguished_name = dn
x509_extensions = v3_ca
prompt = no

[dn]
CN = admin-frame-prod-rehearsal-ca

[v3_ca]
basicConstraints = critical,CA:TRUE
keyUsage = critical,keyCertSign,cRLSign
EOF
openssl req -x509 -new -nodes -key "$OUT/ca.key" -sha256 -days 3650 \
  -config "$OUT/ca.cnf" -out "$OUT/ca.crt"

openssl genrsa -out "$OUT/server.key" 2048
write_req_cnf "$OUT/server.cnf" "config-api"
openssl req -new -key "$OUT/server.key" -config "$OUT/server.cnf" -out "$OUT/server.csr"
cat >"$OUT/server.ext" <<'EOF'
subjectAltName=DNS:localhost,DNS:config-api,IP:127.0.0.1
extendedKeyUsage=serverAuth
EOF
openssl x509 -req -in "$OUT/server.csr" -CA "$OUT/ca.crt" -CAkey "$OUT/ca.key" -CAcreateserial \
  -out "$OUT/server.crt" -days 825 -sha256 -extfile "$OUT/server.ext"

for role in "${ROLES[@]}"; do
  openssl genrsa -out "$OUT/client-${role}.key" 2048
  write_req_cnf "$OUT/client-${role}.cnf" "$role"
  openssl req -new -key "$OUT/client-${role}.key" -config "$OUT/client-${role}.cnf" -out "$OUT/client-${role}.csr"
  # 仅 CN=<role>：mTLS=require 时身份取 CN，与 CONFIG_SERVICE_IDENTITY / grant 白名单对齐。
  cat >"$OUT/client-${role}.ext" <<'EOF'
extendedKeyUsage=clientAuth
EOF
  openssl x509 -req -in "$OUT/client-${role}.csr" -CA "$OUT/ca.crt" -CAkey "$OUT/ca.key" -CAcreateserial \
    -out "$OUT/client-${role}.crt" -days 825 -sha256 -extfile "$OUT/client-${role}.ext"
  rm -f "$OUT/client-${role}.csr" "$OUT/client-${role}.ext" "$OUT/client-${role}.cnf"
done

# 兼容旧路径：默认 client 指向 config-api（健康检查 / 手工 curl）。
cp -f "$OUT/client-config-api.crt" "$OUT/client.crt"
cp -f "$OUT/client-config-api.key" "$OUT/client.key"

rm -f "$OUT/server.csr" "$OUT/server.ext" "$OUT/server.cnf" "$OUT/ca.cnf" "$OUT/ca.srl"
chmod 600 "$OUT"/*.key 2>/dev/null || true
printf 'OK: 证书已写入 %s（含各进程 client-*.crt）\n' "$OUT"
printf 'NOTE: 若服务已在运行，请 make prod-restart 使新证书生效。\n'
