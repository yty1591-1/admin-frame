#!/usr/bin/env bash
# 文件中心门禁（docs/design/filestore/filestore.md §16）。
set -euo pipefail

ROOT="$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)"
cd "${ROOT}"

if ! command -v go >/dev/null 2>&1; then
  # 优先 Linux 原生 go；Windows go.exe 在 WSL 下 command -v 常找不到无后缀名。
  # 用数组承接 glob，避免「Program Files」空格被 for 拆词。
  shopt -s nullglob
  candidates=(/usr/local/go/bin "${HOME}/go/bin" /mnt/c/Progra*/Go/bin /c/Progra*/Go/bin)
  shopt -u nullglob
  for candidate in "${candidates[@]}"; do
    if [[ -x "${candidate}/go" ]]; then
      export PATH="${candidate}:${PATH}"
      break
    fi
  done
fi

FAIL=0

echo "==> FS-01: OpenAPI paths + entry \$ref"
for ch in admin biz c; do
  path_file="api/openapi/paths/${ch}/files.yaml"
  schema_file="api/openapi/schemas/${ch}/files.yaml"
  entry="api/openapi/${ch}.yaml"
  if [[ ! -f "${path_file}" ]]; then
    echo "    ERROR: missing ${path_file}" >&2
    FAIL=1
    continue
  fi
  if [[ ! -f "${schema_file}" ]]; then
    echo "    ERROR: missing ${schema_file}" >&2
    FAIL=1
  fi
  if ! grep -q "paths/${ch}/files.yaml" "${entry}"; then
    echo "    ERROR: ${entry} does not \$ref paths/${ch}/files.yaml" >&2
    FAIL=1
  else
    echo "    OK: ${ch} files paths mounted"
  fi
done

echo "==> FS-02: storage:* permission codes"
# catalog.go 引用 iam.Perm* 常量而非字面量，故三处分别按字面量/常量名对账。
PAIRS=(
  "storage:object:read|PermStorageObjectRead"
  "storage:object:write|PermStorageObjectWrite"
  "storage:object:delete|PermStorageObjectDelete"
  "storage:quota:read|PermStorageQuotaRead"
  "storage:quota:write|PermStorageQuotaWrite"
)
for pair in "${PAIRS[@]}"; do
  code="${pair%%|*}"
  const="${pair##*|}"
  missing=()
  grep -q "${code}" internal/iam/perm.go || missing+=("perm.go")
  grep -rq "${const}" internal/iam/catalog/ --include='*.go' || missing+=("catalog")
  grep -q "${code}" docs/iam/PERMISSIONS.md || missing+=("PERMISSIONS.md")
  if [[ ${#missing[@]} -gt 0 ]]; then
    echo "    ERROR: ${code} missing in: ${missing[*]}" >&2
    FAIL=1
  else
    echo "    OK: ${code}"
  fi
  # 迁移种子四处同步（docs/design/filestore/filestore.md §16 / FS-R06）。
  if ! grep -q "${code}" migrations/000045_seed_filestore_permissions.up.sql 2>/dev/null; then
    echo "    ERROR: ${code} missing in migrations/000045_seed_filestore_permissions.up.sql" >&2
    FAIL=1
  fi
done

echo "==> FS-03: file.* audit actions code <-> EVENTS.md"
mapfile -t CODE < <(
  grep -E 'ActionFile[A-Za-z]+ *= *"file\.[a-z_]+"' internal/shared/audit/actions.go \
    | sed -E 's/.*"((file\.[a-z_]+))".*/\1/' | sort -u
)
mapfile -t DOC < <(
  grep -E '^\| `file\.[a-z_]+`' docs/audit/EVENTS.md \
    | grep -o '`file\.[a-z_]*`' | tr -d '`' | sort -u
)
if [[ ${#CODE[@]} -eq 0 ]]; then
  echo "    ERROR: no file.* action constants in actions.go" >&2
  FAIL=1
elif [[ ${#DOC[@]} -eq 0 ]]; then
  echo "    ERROR: no file.* actions in docs/audit/EVENTS.md" >&2
  FAIL=1
else
  MISSING_IN_DOC=$(comm -23 <(printf '%s\n' "${CODE[@]}") <(printf '%s\n' "${DOC[@]}"))
  MISSING_IN_CODE=$(comm -13 <(printf '%s\n' "${CODE[@]}") <(printf '%s\n' "${DOC[@]}"))
  if [[ -n "${MISSING_IN_DOC}" ]]; then
    echo "    ERROR: actions in code but missing in EVENTS.md:" >&2
    echo "${MISSING_IN_DOC}" | sed 's/^/      /' >&2
    FAIL=1
  fi
  if [[ -n "${MISSING_IN_CODE}" ]]; then
    echo "    ERROR: actions in EVENTS.md but missing in code:" >&2
    echo "${MISSING_IN_CODE}" | sed 's/^/      /' >&2
    FAIL=1
  fi
fi
[[ ${FAIL} -eq 0 ]] && echo "    OK: file.* actions in sync (${#CODE[@]} actions)"

echo "==> FS-04: filestore config keys declared in configcenter/spec"
if grep -rqE 'filestore\.(enabled|bucket|max_file_bytes|single_put_max_bytes|ticket_ttl)' \
  internal/configcenter/spec/ --include='*.go' --include='*.yaml' --include='*.yml'; then
  echo "    OK: filestore keys present in configcenter/spec"
else
  echo "    ERROR: filestore.* keys missing from configcenter/spec" >&2
  FAIL=1
fi

echo "==> FS-05: mandatory authz test function names + run"
REQUIRED_TESTS=(
  TestFilestoreCrossTenantDenied
  TestFilestoreSelfScopeOnly
  TestFilestoreQuotaExceeded
)
RUN_FILTER=""
for name in "${REQUIRED_TESTS[@]}"; do
  if grep -rqE "func ${name}\(" internal/filestore/ --include='*_test.go'; then
    echo "    OK: ${name} declared"
    if [[ -z "${RUN_FILTER}" ]]; then
      RUN_FILTER="${name}"
    else
      RUN_FILTER="${RUN_FILTER}|${name}"
    fi
  else
    echo "    ERROR: missing required test ${name}" >&2
    FAIL=1
  fi
done
if [[ -n "${RUN_FILTER}" ]] && command -v go >/dev/null 2>&1; then
  if go test ./internal/filestore/app/ -count=1 -run "${RUN_FILTER}" >/dev/null 2>&1; then
    echo "    OK: authz tests passed (-run ${RUN_FILTER})"
  else
    echo "    ERROR: authz tests failed (-run ${RUN_FILTER})" >&2
    go test ./internal/filestore/app/ -count=1 -run "${RUN_FILTER}" >&2 || true
    FAIL=1
  fi
fi

echo "==> FS-06: tenant lifecycle boundary file_object"
if ! grep -q 'file_object' docs/design/tenant/tenant-data-lifecycle.md; then
  echo "    ERROR: docs/design/tenant/tenant-data-lifecycle.md missing file_object boundary" >&2
  FAIL=1
else
  echo "    OK: tenant-data-lifecycle mentions file_object"
fi
if ! grep -q 'buildFilestoreBoundary\|PurgeBoundary\|file_object' cmd/internal/tenantruntime/purge.go; then
  echo "    ERROR: tenantruntime/purge.go does not mount filestore Boundary" >&2
  FAIL=1
else
  echo "    OK: tenantruntime mounts filestore Boundary"
fi

echo "==> FS-07: filestore config defaults / validate tests"
if ! command -v go >/dev/null 2>&1; then
  echo "    ERROR: go not found in PATH" >&2
  FAIL=1
elif go test ./internal/filestore/config/ -count=1 >/dev/null 2>&1; then
  echo "    OK: filestore config tests passed"
else
  echo "    ERROR: filestore config tests failed" >&2
  go test ./internal/filestore/config/ -count=1 >&2 || true
  FAIL=1
fi

echo "==> FS-08: non-goals + ADR-0020 Accepted"
if grep -A30 -E '^## .*非目标|^### .*非目标' docs/design/filestore/filestore.md | grep -qiE '提供 CDN|交付变体|thumbnail CDN'; then
  echo "    ERROR: docs/design/filestore/filestore.md non-goals must not promise CDN/variant delivery" >&2
  FAIL=1
else
  echo "    OK: non-goals do not promise CDN/variant"
fi
ADR_FILE=$(find docs/adr -iname '*0020*' -type f 2>/dev/null | head -n1 || true)
if [[ -n "${ADR_FILE}" ]] && grep -qiE 'Accepted' "${ADR_FILE}"; then
  echo "    OK: ADR-0020 Accepted (${ADR_FILE})"
else
  echo "    ERROR: ADR-0020 must be Accepted" >&2
  FAIL=1
fi

echo "==> FS-09: file_upload_ticket DDL includes file_id (FS-R01)"
TICKET_DDL_OK=0
if grep -A40 'CREATE TABLE IF NOT EXISTS file_upload_ticket' migrations/000044_create_filestore.up.sql \
  | grep -qE '[[:space:]]file_id[[:space:]]'; then
  TICKET_DDL_OK=1
fi
if [[ ${TICKET_DDL_OK} -eq 1 ]] && grep -q 'file_id' internal/filestore/infrastructure/persistence/ticket.go; then
  echo "    OK: ticket DDL and persistence include file_id"
else
  echo "    ERROR: file_upload_ticket must declare file_id and persistence must read/write it" >&2
  FAIL=1
fi

echo "==> FS-10: filestoreruntime auto-injects QuotaEnforcer (FS-R02)"
if grep -q 'resolveQuotaPort' cmd/internal/filestoreruntime/runtime.go \
  && grep -q 'NewQuotaEnforcer' cmd/internal/filestoreruntime/runtime.go; then
  echo "    OK: resolveQuotaPort + NewQuotaEnforcer present"
else
  echo "    ERROR: filestoreruntime must auto-wire storage quota via resolveQuotaPort/NewQuotaEnforcer" >&2
  FAIL=1
fi

if [[ ${FAIL} -ne 0 ]]; then
  echo "FAIL: check-filestore" >&2
  exit 1
fi
echo "OK: filestore"
