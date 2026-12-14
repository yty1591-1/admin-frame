package app_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/infrastructure/memory"
)

type unavailableReleases struct {
	domain.ReleaseRepository
}

func (unavailableReleases) Get(context.Context, int64) (domain.Release, error) {
	panic("unchanged snapshot must not load release")
}

// seedSensitiveItem 写入一个敏感配置键与版本 1。
func seedSensitiveItem(t *testing.T, repos *memory.Repositories, id int64, key, value string) int64 {
	t.Helper()
	item := domain.Item{
		ID: id, Env: domain.EnvDev, Namespace: "platform", Key: key,
		ValueType: domain.ValueTypeString, Description: "敏感键", Owner: "team-platform",
		Sensitive: true, Status: domain.ItemStatusDraft, CurrentVersion: 1, Version: 1,
		CreatedBy: "admin-1", UpdatedBy: "admin-1", CreatedAt: testNow, UpdatedAt: testNow,
	}
	if err := repos.Items.Create(context.Background(), item); err != nil {
		t.Fatalf("seed sensitive item %s: %v", key, err)
	}
	raw := jsonString(value)
	version := domain.ItemVersion{
		ID: id + 1000, ItemID: item.ID, Version: 1, ValueJSON: raw,
		ValueHash: domain.HashValueJSON(raw), ChangeSummary: "seed", CreatedBy: "admin-1", CreatedAt: testNow,
	}
	if err := repos.Items.AppendVersion(context.Background(), version); err != nil {
		t.Fatalf("seed sensitive item version %s: %v", key, err)
	}
	return item.ID
}

func TestPublishExcludesSensitiveAndClientLoads(t *testing.T) {
	repos := memory.New()
	service, err := app.NewReleaseService(repos.Items, repos.Releases, repos.Pointers,
		&fakeEmitter{}, newIDs(), app.Options{
			Service: "admin-api", Now: func() time.Time { return testNow },
		})
	if err != nil {
		t.Fatalf("new release service: %v", err)
	}
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "15s")
	sensitiveID := seedSensitiveItem(t, repos, 1002, "smtp.password", "secret")

	release, err := service.CreateRelease(ctx, app.CreateReleaseInput{
		Env: "dev", Namespace: "platform", Name: "拉取发布", Strategy: domain.StrategyAll,
		Entries: []app.SnapshotEntry{
			{ItemID: itemID, ItemVersion: 1},
			{ItemID: sensitiveID, ItemVersion: 1},
		},
		Actor: testActor,
	})
	if err != nil {
		t.Fatalf("create release: %v", err)
	}

	published, err := service.Publish(ctx, release.ID, nil, testActor)
	if err != nil {
		t.Fatalf("publish: %v", err)
	}
	if published.SnapshotSignature != "" || published.SnapshotKeyID != "" {
		t.Fatalf("publish must leave signature empty: %+v", published)
	}

	snapshots, err := app.NewSnapshotService(repos.Items, repos.Releases, repos.Pointers)
	if err != nil {
		t.Fatalf("new snapshot service: %v", err)
	}
	// 304 快速路径只读指针；即使 release 仓储不可用也不应访问它。
	pointerOnly, err := app.NewSnapshotService(repos.Items, unavailableReleases{ReleaseRepository: repos.Releases}, repos.Pointers)
	if err != nil {
		t.Fatal(err)
	}
	pointer, err := repos.Pointers.Get(ctx, "dev", "platform")
	if err != nil {
		t.Fatal(err)
	}
	if _, unchanged, err := pointerOnly.LoadIfChanged(ctx, "dev", "platform", app.ReleaseKey(pointer.ActiveReleaseID, pointer.Version)); err != nil || !unchanged {
		t.Fatalf("unchanged snapshot should only read pointer: unchanged=%v err=%v", unchanged, err)
	}
	snapshot, err := snapshots.Load(ctx, "dev", "platform")
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if err := snapshot.ValidateIntegrity(); err != nil {
		t.Fatalf("validate snapshot: %v", err)
	}
	if got := string(snapshot.Values["http.timeout"]); got != `"15s"` {
		t.Fatalf("snapshot value = %s, want \"15s\" JSON", got)
	}
	if snapshot.SchemaVersion != 2 {
		t.Fatalf("schema_version = %d, want 2", snapshot.SchemaVersion)
	}
	if _, ok := snapshot.Values["smtp.password"]; ok {
		t.Fatal("sensitive value must not be exposed in snapshot")
	}
	if len(snapshot.Items) != 2 || snapshot.SnapshotSize != 2 {
		t.Fatalf("snapshot items = %d size = %d, want 2", len(snapshot.Items), snapshot.SnapshotSize)
	}
}

// TestLegacyValueHashStillAssemblesValidSnapshot 回归：迁移后 ItemVersion 可能仍存
// SHA-256(legacy 文本)，而 ValueJSON 已是 canonical JSON；发布与 Load 须按 ValueJSON 重算哈希。
func TestLegacyValueHashStillAssemblesValidSnapshot(t *testing.T) {
	repos := memory.New()
	service, err := app.NewReleaseService(repos.Items, repos.Releases, repos.Pointers,
		&fakeEmitter{}, newIDs(), app.Options{
			Service: "admin-api", Now: func() time.Time { return testNow }, Specs: testSpecs(t),
		})
	if err != nil {
		t.Fatalf("new release service: %v", err)
	}
	ctx := context.Background()

	item := domain.Item{
		ID: 2001, Env: domain.EnvDev, Namespace: "platform", Key: "http.timeout",
		ValueType: domain.ValueTypeDuration, Description: "legacy hash", Owner: "team-platform",
		Status: domain.ItemStatusDraft, CurrentVersion: 1, Version: 1,
		CreatedBy: "admin-1", UpdatedBy: "admin-1", CreatedAt: testNow, UpdatedAt: testNow,
	}
	if err := repos.Items.Create(ctx, item); err != nil {
		t.Fatalf("create item: %v", err)
	}
	valueJSON := jsonString("10s")
	legacySum := sha256.Sum256([]byte("10s"))
	legacyHash := hex.EncodeToString(legacySum[:])
	canonicalHash := domain.HashValueJSON(valueJSON)
	if legacyHash == canonicalHash {
		t.Fatal("legacy text hash must differ from canonical JSON hash")
	}
	if err := repos.Items.AppendVersion(ctx, domain.ItemVersion{
		ID: 3001, ItemID: item.ID, Version: 1, ValueJSON: valueJSON,
		ValueHash: legacyHash, ChangeSummary: "migrated", CreatedBy: "admin-1", CreatedAt: testNow,
	}); err != nil {
		t.Fatalf("append legacy version: %v", err)
	}

	release, err := service.CreateRelease(ctx, app.CreateReleaseInput{
		Env: "dev", Namespace: "platform", Name: "legacy-hash", Strategy: domain.StrategyAll,
		Entries: []app.SnapshotEntry{{ItemID: item.ID, ItemVersion: 1}},
		Actor:   testActor,
	})
	if err != nil {
		t.Fatalf("create release: %v", err)
	}
	items, err := repos.Releases.ListItems(ctx, release.ID)
	if err != nil || len(items) != 1 {
		t.Fatalf("list release items: len=%d err=%v", len(items), err)
	}
	if items[0].ValueHash != canonicalHash {
		t.Fatalf("release item value_hash = %s, want canonical %s (not legacy %s)",
			items[0].ValueHash, canonicalHash, legacyHash)
	}
	if release.SnapshotHash != app.SnapshotHash(items) {
		t.Fatalf("release snapshot_hash must use recalculated item hashes")
	}

	if _, err := service.Publish(ctx, release.ID, nil, testActor); err != nil {
		t.Fatalf("publish: %v", err)
	}
	snapshots, err := app.NewSnapshotService(repos.Items, repos.Releases, repos.Pointers)
	if err != nil {
		t.Fatalf("new snapshot service: %v", err)
	}
	snapshot, err := snapshots.Load(ctx, "dev", "platform")
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if err := snapshot.ValidateIntegrity(); err != nil {
		t.Fatalf("ValidateIntegrity: %v", err)
	}
	if snapshot.Items[0].ValueHash != canonicalHash {
		t.Fatalf("assembled value_hash = %s, want %s", snapshot.Items[0].ValueHash, canonicalHash)
	}
}

// TestSnapshotLoadHealsStaleReleaseHashes 已生效发布若仍含 legacy 条目哈希，
// Load 组装时仍按 ValueJSON 重算并可通过 ValidateIntegrity。
func TestSnapshotLoadHealsStaleReleaseHashes(t *testing.T) {
	repos := memory.New()
	ctx := context.Background()
	itemID := seedItem(t, repos, 4001, "http.timeout", "10s")
	version, err := repos.Items.GetVersion(ctx, itemID, 1)
	if err != nil {
		t.Fatalf("get version: %v", err)
	}
	legacySum := sha256.Sum256([]byte("10s"))
	legacyHash := hex.EncodeToString(legacySum[:])
	canonicalHash := domain.HashValueJSON(version.ValueJSON)
	if legacyHash == canonicalHash {
		t.Fatal("legacy text hash must differ from canonical JSON hash")
	}

	now := testNow
	release := domain.Release{
		ID: 5001, Env: domain.EnvDev, Namespace: "platform", ReleaseNo: 1,
		Name: "stale-hashes", Status: domain.ReleaseStatusActive, Strategy: domain.StrategyAll,
		SnapshotHash: "deadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeefdeadbeef",
		SnapshotSize: 1, CreatedBy: "admin-1", PublishedAt: &now, CreatedAt: now, UpdatedAt: now,
	}
	staleItems := []domain.ReleaseItem{{
		ReleaseID: release.ID, ItemID: itemID, ItemVersion: 1,
		ConfigKey: "http.timeout", ValueHash: legacyHash,
	}}
	if err := repos.Releases.Create(ctx, release, staleItems); err != nil {
		t.Fatalf("create stale release: %v", err)
	}
	if err := repos.Pointers.Create(ctx, domain.Pointer{
		Env: domain.EnvDev, Namespace: "platform", ActiveReleaseID: release.ID,
		Version: 1, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create pointer: %v", err)
	}

	snapshots, err := app.NewSnapshotService(repos.Items, repos.Releases, repos.Pointers)
	if err != nil {
		t.Fatalf("new snapshot service: %v", err)
	}
	snapshot, err := snapshots.Load(ctx, "dev", "platform")
	if err != nil {
		t.Fatalf("load snapshot: %v", err)
	}
	if err := snapshot.ValidateIntegrity(); err != nil {
		t.Fatalf("ValidateIntegrity: %v", err)
	}
	if snapshot.Items[0].ValueHash != canonicalHash {
		t.Fatalf("assembled value_hash = %s, want %s", snapshot.Items[0].ValueHash, canonicalHash)
	}
}
