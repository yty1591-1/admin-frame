#!/usr/bin/env bash
# CI-06 / DEP-04：govulncheck 门禁（支持受控例外）。
#
# 例外来源：deps/vuln-allowlist.txt（<OSV> <到期日> <ADR>）。
# 仅放行「本仓库代码可达」（=== Symbol Results ===）且已登记的漏洞；
# 未登记或已过期的漏洞仍然阻断；工具本身执行失败不视为通过。
#
# 网络抖动：govulncheck 从 vuln.go.dev 拉漏洞库，受限网络/跨境链路会间歇性
# 返回 `unexpected EOF`、`connection reset`、`i/o timeout` 等。这类失败与
# 「发现漏洞」是两回事，脚本只对**传输错误**做有界重试（默认 3 次），
# 重试耗尽仍失败；判定口径、白名单与退出码语义完全不变。
#   VULN_FETCH_RETRIES   重试次数，默认 3
#   VULN_FETCH_DELAY     首次退避秒数，默认 5（指数增长）
#   GOVULNDB             漏洞库地址（可指向可用镜像；govulncheck 原生支持）
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
ALLOWLIST="${ROOT}/deps/vuln-allowlist.txt"

cd "$ROOT"

out="$(mktemp)"
trap 'rm -f "$out"' EXIT

read -r -a tool <<< "${GOVULNCHECK:-go run golang.org/x/vuln/cmd/govulncheck@v1.1.4}"

# 只匹配漏洞库拉取阶段的传输层故障；任何解析/编译/数据库结构错误都不算。
is_transport_error() {
	grep -qiE 'unexpected EOF|connection reset|connection refused|i/o timeout|tls handshake timeout|temporary failure in name resolution|net/http: TLS|502 Bad Gateway|503 Service Unavailable|504 Gateway Timeout|server misbehaving' "$1"
}

attempts="${VULN_FETCH_RETRIES:-3}"
delay="${VULN_FETCH_DELAY:-5}"
if ! [[ "${attempts}" =~ ^[1-9][0-9]*$ ]]; then
	echo "ERROR: VULN_FETCH_RETRIES 必须是正整数（当前: ${attempts}）" >&2
	exit 1
fi

rc=0
for ((i = 1; i <= attempts; i++)); do
	set +e
	"${tool[@]}" ./... >"${out}" 2>&1
	rc=$?
	set -e

	[ "${rc}" -eq 0 ] && break
	# 3（或 go run 转述的 "exit status 3"）= 真发现漏洞，不再重试。
	if [ "${rc}" -eq 3 ] || grep -q "exit status 3" "${out}"; then
		break
	fi
	if ! is_transport_error "${out}"; then
		break
	fi
	if [ "${i}" -lt "${attempts}" ]; then
		echo "WARN: govulncheck 拉取漏洞库失败（第 ${i}/${attempts} 次，${delay}s 后重试）：$(grep -m1 -iE 'unexpected EOF|connection reset|i/o timeout|TLS|502|503|504' "${out}" || true)" >&2
		sleep "${delay}"
		delay=$((delay * 2))
	fi
done

if [ "${rc}" -eq 0 ]; then
	echo "OK: govulncheck 未发现代码可达漏洞"
	exit 0
fi

# govulncheck 以 3 表示「发现漏洞」；通过 go run 调用时外层会转成 1 并输出
# "exit status 3"。其他退出码是工具/环境异常，必须暴露。
if [ "${rc}" -ne 3 ] && ! grep -q "exit status 3" "${out}"; then
	cat "${out}"
	if is_transport_error "${out}"; then
		echo "ERROR: govulncheck 无法拉取漏洞库（重试 ${attempts} 次仍失败，属环境问题而非漏洞发现）。" >&2
		echo "       可设 GOVULNDB 指向可用镜像，或 VULN_FETCH_RETRIES/VULN_FETCH_DELAY 调整重试。" >&2
	else
		echo "ERROR: govulncheck 执行失败（exit ${rc}）" >&2
	fi
	exit 1
fi

ids="$(awk '/^=== Symbol Results ===/{f=1;next} /^=== /{f=0} f && /^Vulnerability #/{print $NF}' "${out}" | sort -u)"

if [ -z "${ids}" ]; then
	cat "${out}"
	echo "ERROR: govulncheck 失败但未解析到代码可达漏洞编号" >&2
	exit 1
fi

unapproved=""
for id in ${ids}; do
	entry="$(awk -v id="${id}" '$1 == id && $0 !~ /^#/ {print; exit}' "${ALLOWLIST}" 2>/dev/null || true)"
	if [ -z "${entry}" ]; then
		unapproved="${unapproved} ${id}(未登记)"
		continue
	fi
	expiry="$(printf '%s\n' "${entry}" | awk '{print $2}')"
	adr="$(printf '%s\n' "${entry}" | awk '{print $3}')"
	if ! expiry_ts="$(date -d "${expiry}" +%s 2>/dev/null)"; then
		unapproved="${unapproved} ${id}(到期日非法:${expiry})"
		continue
	fi
	if [ "${expiry_ts}" -lt "$(date +%s)" ]; then
		unapproved="${unapproved} ${id}(已过期:${expiry})"
		continue
	fi
	echo "WARN: ${id} 已登记为受控例外（${adr:-ADR 未填}，到期 ${expiry}）"
done

if [ -n "${unapproved}" ]; then
	cat "${out}"
	echo "ERROR: 未获批准的漏洞:${unapproved}" >&2
	exit 1
fi

echo "OK: 代码可达漏洞均在受控例外内"
