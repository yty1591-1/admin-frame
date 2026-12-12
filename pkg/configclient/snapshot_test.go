package configclient

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/pkg/configjson"
)

func buildSnapshot(t *testing.T, values map[string]string) Snapshot {
	t.Helper()
	items := make([]Item, 0, len(values))
	i := int64(1)
	for key, value := range values {
		sum := sha256.Sum256([]byte(value))
		items = append(items, Item{
			ConfigKey: key, ItemID: i, ItemVersion: 1,
			ValueHash: hex.EncodeToString(sum[:]),
		})
		i++
	}
	return Snapshot{
		Env: "dev", Namespace: "platform", ReleaseID: 1, ReleaseNo: 1,
		SnapshotHash: HashItems(items), SnapshotSize: len(items),
		GeneratedAt: time.Unix(1_700_000_000, 0).UTC(),
		Items:       items, Values: values,
	}
}

// canonicalJSONValueHash 模拟 Task 3 发布后条目 value_hash（canonical JSON 字节哈希）。
func canonicalJSONValueHash(t *testing.T, legacyDisplay string) string {
	t.Helper()
	quoted, err := json.Marshal(legacyDisplay)
	if err != nil {
		t.Fatalf("json.Marshal(%q) = %v", legacyDisplay, err)
	}
	h, err := configjson.Hash(quoted)
	if err != nil {
		t.Fatalf("configjson.Hash = %v", err)
	}
	return h
}

func buildSnapshotWithCanonicalJSONHashes(t *testing.T, values map[string]string) Snapshot {
	t.Helper()
	items := make([]Item, 0, len(values))
	i := int64(1)
	for key, value := range values {
		items = append(items, Item{
			ConfigKey: key, ItemID: i, ItemVersion: 1,
			ValueHash: canonicalJSONValueHash(t, value),
		})
		i++
	}
	return Snapshot{
		Env: "dev", Namespace: "platform", ReleaseID: 1, ReleaseNo: 1,
		SnapshotHash: HashItems(items), SnapshotSize: len(items),
		GeneratedAt: time.Unix(1_700_000_000, 0).UTC(),
		Items:       items, Values: values,
	}
}

func TestValidateIntegrityAccepts(t *testing.T) {
	snapshot := buildSnapshot(t, map[string]string{"http.read_timeout": "5s"})
	if err := snapshot.ValidateIntegrity(); err != nil {
		t.Fatalf("ValidateIntegrity = %v", err)
	}
}

func TestValidateIntegrityRejectsHashMismatch(t *testing.T) {
	snapshot := buildSnapshot(t, map[string]string{"http.read_timeout": "5s"})
	snapshot.SnapshotHash = "deadbeef"
	if err := snapshot.ValidateIntegrity(); !errors.Is(err, ErrSnapshotHashMismatch) {
		t.Fatalf("err = %v, want ErrSnapshotHashMismatch", err)
	}
}

func TestValidateIntegrityRejectsSizeMismatch(t *testing.T) {
	snapshot := buildSnapshot(t, map[string]string{"http.read_timeout": "5s"})
	snapshot.SnapshotSize = 99
	if err := snapshot.ValidateIntegrity(); !errors.Is(err, ErrSnapshotSizeMismatch) {
		t.Fatalf("err = %v, want ErrSnapshotSizeMismatch", err)
	}
}

func TestValidateIntegrityRejectsValueMismatch(t *testing.T) {
	snapshot := buildSnapshot(t, map[string]string{"http.read_timeout": "5s"})
	snapshot.Values["http.read_timeout"] = "tampered"
	if err := snapshot.ValidateIntegrity(); !errors.Is(err, ErrSnapshotValueMismatch) {
		t.Fatalf("err = %v, want ErrSnapshotValueMismatch", err)
	}
}

func TestValidateIntegrityAcceptsLegacyDisplayWithCanonicalJSONHash(t *testing.T) {
	snapshot := buildSnapshotWithCanonicalJSONHashes(t, map[string]string{"http.read_timeout": "10s"})
	if err := snapshot.ValidateIntegrity(); err != nil {
		t.Fatalf("ValidateIntegrity = %v", err)
	}
}

func TestValidateIntegrityRejectsLegacyDisplayWhenCanonicalJSONHashMismatch(t *testing.T) {
	// 条目哈希按另一展示串的 JSON canonical 计算，Values 仍为 legacy「10s」。
	snapshot := buildSnapshotWithCanonicalJSONHashes(t, map[string]string{"http.read_timeout": "11s"})
	snapshot.Values["http.read_timeout"] = "10s"
	if err := snapshot.ValidateIntegrity(); !errors.Is(err, ErrSnapshotValueMismatch) {
		t.Fatalf("err = %v, want ErrSnapshotValueMismatch", err)
	}
}
