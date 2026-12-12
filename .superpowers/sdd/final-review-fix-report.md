# Final review fix report

## Critical: legacy value_hash vs ValueJSON

**Status:** FIXED  
**Date:** 2026-12-12

### Problem

After migration `000066`, `ItemVersion.value_hash` may remain `SHA-256(legacy text)` while `ValueJSON` is canonical JSON. Snapshot Load compared / copied stale hashes; CreateRelease / bootstrap / reset / rollback copied `version.ValueHash`, so empty republish did not heal and clients failed integrity checks.

### Fix

- Snapshot Load, CreateRelease (`resolveEntries`), bootstrap, reset-defaults, and rollback now set item `ValueHash` from `HashValueJSONErr(ValueJSON)` and compute `snapshot_hash` from those recalculated hashes.
- Live-path recalculation is mandatory; no backfill helper (documented in runbook).
- Regression: legacy `ValueJSON="10s"` + `ValueHash=sha256("10s")` still yields valid snapshot after publish / Load / `ValidateIntegrity`; stale active release rows also heal on Load.

### Commits

- `fix(configcenter): 快照与发布按 ValueJSON 重算 value_hash`
- `docs(configcenter): 修订 runbook 哈希对齐与部署顺序`

### Tests

```text
go test ./internal/configcenter/... ./pkg/configclient/... -count=1
```

PASS.
