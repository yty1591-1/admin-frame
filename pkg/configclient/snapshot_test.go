package configclient

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/pkg/configjson"
)

func buildSnapshot(t *testing.T, values map[string]json.RawMessage) Snapshot {
	t.Helper()
	items := make([]Item, 0, len(values))
	i := int64(1)
	for key, value := range values {
		h, err := configjson.Hash(value)
		if err != nil {
			t.Fatalf("configjson.Hash(%s) = %v", key, err)
		}
		items = append(items, Item{
			ConfigKey: key, ItemID: i, ItemVersion: 1, ValueHash: h,
		})
		i++
	}
	return Snapshot{
		SchemaVersion: RequiredSchemaVersion,
		Env:           "dev", Namespace: "platform", ReleaseID: 1, ReleaseNo: 1,
		SnapshotHash: HashItems(items), SnapshotSize: len(items),
		GeneratedAt:  time.Unix(1_700_000_000, 0).UTC(),
		Items:        items, Values: values,
	}
}

func buildSnapshotFromStrings(t *testing.T, values map[string]string) Snapshot {
	t.Helper()
	raw := make(map[string]json.RawMessage, len(values))
	for key, value := range values {
		encoded, err := json.Marshal(value)
		if err != nil {
			t.Fatalf("json.Marshal(%q) = %v", value, err)
		}
		raw[key] = encoded
	}
	return buildSnapshot(t, raw)
}

func TestValidateIntegrityAccepts(t *testing.T) {
	snapshot := buildSnapshotFromStrings(t, map[string]string{"http.read_timeout": "5s"})
	if err := snapshot.ValidateIntegrity(); err != nil {
		t.Fatalf("ValidateIntegrity = %v", err)
	}
}

func TestValidateIntegrityRejectsHashMismatch(t *testing.T) {
	snapshot := buildSnapshotFromStrings(t, map[string]string{"http.read_timeout": "5s"})
	snapshot.SnapshotHash = "deadbeef"
	if err := snapshot.ValidateIntegrity(); !errors.Is(err, ErrSnapshotHashMismatch) {
		t.Fatalf("err = %v, want ErrSnapshotHashMismatch", err)
	}
}

func TestValidateIntegrityRejectsSizeMismatch(t *testing.T) {
	snapshot := buildSnapshotFromStrings(t, map[string]string{"http.read_timeout": "5s"})
	snapshot.SnapshotSize = 99
	if err := snapshot.ValidateIntegrity(); !errors.Is(err, ErrSnapshotSizeMismatch) {
		t.Fatalf("err = %v, want ErrSnapshotSizeMismatch", err)
	}
}

func TestValidateIntegrityRejectsValueMismatch(t *testing.T) {
	snapshot := buildSnapshotFromStrings(t, map[string]string{"http.read_timeout": "5s"})
	snapshot.Values["http.read_timeout"] = json.RawMessage(`"tampered"`)
	if err := snapshot.ValidateIntegrity(); !errors.Is(err, ErrSnapshotValueMismatch) {
		t.Fatalf("err = %v, want ErrSnapshotValueMismatch", err)
	}
}

func TestSnapshotRejectsMissingSchemaVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "snapshot.json")
	raw := []byte(`{"env":"local","namespace":"platform","values":{"k":"v"},"items":[],"snapshot_size":0,"snapshot_hash":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"}`)
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write: %v", err)
	}
	store, err := NewFileStore(path)
	if err != nil {
		t.Fatalf("NewFileStore: %v", err)
	}
	if _, err := store.Load(context.Background()); !errors.Is(err, ErrSnapshotSchemaVersion) {
		t.Fatalf("Load = %v, want ErrSnapshotSchemaVersion", err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("invalid schema cache must be discarded, stat = %v", err)
	}
}

func TestSnapshotValuesNativeArray(t *testing.T) {
	value := json.RawMessage(`["a"]`)
	h, err := configjson.Hash(value)
	if err != nil {
		t.Fatalf("configjson.Hash = %v", err)
	}
	items := []Item{{
		ConfigKey: "aud", ItemID: 1, ItemVersion: 1, ValueHash: h,
	}}
	s := Snapshot{
		SchemaVersion: RequiredSchemaVersion,
		Env:           "dev", Namespace: "platform",
		SnapshotHash: HashItems(items), SnapshotSize: 1,
		Items: items, Values: map[string]json.RawMessage{"aud": value},
	}
	if err := s.ValidateIntegrity(); err != nil {
		t.Fatalf("ValidateIntegrity = %v", err)
	}
}
