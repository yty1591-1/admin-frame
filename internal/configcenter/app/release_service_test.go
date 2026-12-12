package app_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

// createDraftRelease 创建一个只含单个条目的草稿发布。
func createDraftRelease(t *testing.T, service *app.ReleaseService, itemID int64, name string) domain.Release {
	t.Helper()
	release, err := service.CreateRelease(context.Background(), app.CreateReleaseInput{
		Env: "dev", Namespace: "platform", Name: name, Strategy: domain.StrategyAll,
		Entries: []app.SnapshotEntry{{ItemID: itemID, ItemVersion: 1}},
		Actor:   testActor,
	})
	if err != nil {
		t.Fatalf("create release %s: %v", name, err)
	}
	return release
}

// publishDraft 将草稿直接发布为 active。
func publishDraft(t *testing.T, service *app.ReleaseService, releaseID int64) domain.Release {
	t.Helper()
	published, err := service.Publish(context.Background(), releaseID, nil, testActor)
	if err != nil {
		t.Fatalf("publish release %d: %v", releaseID, err)
	}
	if published.Status != domain.ReleaseStatusActive {
		t.Fatalf("release %d status = %s, want active", releaseID, published.Status)
	}
	return published
}

func TestReleaseLifecycle(t *testing.T) {
	service, repos, emitter := newReleaseService(t)
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "10s")

	release := createDraftRelease(t, service, itemID, "首次发布")
	if release.Status != domain.ReleaseStatusDraft || release.ReleaseNo != 1 || release.SnapshotSize != 1 || release.ItemCount != 1 {
		t.Fatalf("draft release mismatch: %+v", release)
	}
	if !domain.ValidSHA256(release.SnapshotHash) {
		t.Fatalf("snapshot hash is not sha256: %s", release.SnapshotHash)
	}

	published := publishDraft(t, service, release.ID)
	if published.PublishedAt == nil {
		t.Fatalf("published release missing published_at: %+v", published)
	}
	pointer, err := repos.Pointers.Get(ctx, "dev", "platform")
	if err != nil {
		t.Fatalf("get pointer: %v", err)
	}
	if pointer.ActiveReleaseID != release.ID || pointer.Version != 1 {
		t.Fatalf("pointer mismatch: %+v", pointer)
	}

	events := emitter.all()
	if len(events) != 2 {
		t.Fatalf("expected 2 audit events, got %d", len(events))
	}
	if events[0].Action != audit.ActionConfigReleaseCreate || events[0].Reason != "create_release" ||
		events[0].ResourceType != app.ResourceTypeRelease ||
		events[0].Attrs["resource_path"] != "dev/platform/R-1" {
		t.Fatalf("unexpected create audit: %+v", events[0])
	}
	if events[1].Action != audit.ActionConfigReleasePublish {
		t.Fatalf("unexpected publish audit: %+v", events[1])
	}
	if _, ok := events[1].Attrs["pointer_version"]; !ok {
		t.Fatal("publish audit must record pointer version")
	}
}

func TestCreateReleaseRejectsInvalidEntries(t *testing.T) {
	service, repos, _ := newReleaseService(t)
	ctx := context.Background()
	first := seedItem(t, repos, 1001, "http.timeout", "10s")
	second := seedItem(t, repos, 1002, "http.retries", "3")

	base := app.CreateReleaseInput{
		Env: "dev", Namespace: "platform", Name: "非法发布", Strategy: domain.StrategyAll, Actor: testActor,
	}

	duplicated := base
	duplicated.Entries = []app.SnapshotEntry{
		{ItemID: first, ItemVersion: 1}, {ItemID: first, ItemVersion: 1},
	}
	if _, err := service.CreateRelease(ctx, duplicated); err == nil {
		t.Fatal("duplicate entries must be rejected")
	}

	wrongScope := base
	wrongScope.Namespace = "not-platform"
	wrongScope.Entries = []app.SnapshotEntry{{ItemID: first, ItemVersion: 1}}
	if _, err := service.CreateRelease(ctx, wrongScope); err == nil {
		t.Fatal("entry from another namespace must be rejected")
	}

	missingVersion := base
	missingVersion.Entries = []app.SnapshotEntry{{ItemID: second, ItemVersion: 2}}
	if _, err := service.CreateRelease(ctx, missingVersion); err == nil {
		t.Fatal("missing item version must be rejected")
	}

	unknownItem := base
	unknownItem.Entries = []app.SnapshotEntry{{ItemID: 999999, ItemVersion: 1}}
	if _, err := service.CreateRelease(ctx, unknownItem); err == nil {
		t.Fatal("unknown item must be rejected")
	}

	empty := base
	empty.Entries = nil
	if _, err := service.CreateRelease(ctx, empty); err == nil {
		t.Fatal("empty release must be rejected")
	}
}

func TestPublishRules(t *testing.T) {
	service, repos, _ := newReleaseService(t)
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "10s")
	release := createDraftRelease(t, service, itemID, "发布规则")

	publishDraft(t, service, release.ID)
	if _, err := service.Publish(ctx, release.ID, nil, testActor); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("active release must not be published again, got %v", err)
	}

	cancelled := createDraftRelease(t, service, itemID, "已取消")
	if _, err := service.Cancel(ctx, cancelled.ID, "放弃", testActor); err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if _, err := service.Publish(ctx, cancelled.ID, nil, testActor); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("cancelled release must not be published, got %v", err)
	}
}

func TestPublishSupersedesAndPointerConflict(t *testing.T) {
	service, repos, _ := newReleaseService(t)
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "10s")

	first := createDraftRelease(t, service, itemID, "第一版")
	publishDraft(t, service, first.ID)

	second := createDraftRelease(t, service, itemID, "第二版")
	if _, err := service.Publish(ctx, second.ID, int64Ptr(1), testActor); err != nil {
		t.Fatalf("publish second: %v", err)
	}

	storedFirst, err := service.Get(ctx, first.ID)
	if err != nil || storedFirst.Status != domain.ReleaseStatusSuperseded {
		t.Fatalf("first release must be superseded: %v %+v", err, storedFirst)
	}
	storedSecond, err := service.Get(ctx, second.ID)
	if err != nil || storedSecond.Status != domain.ReleaseStatusActive {
		t.Fatalf("second release must be active: %v %+v", err, storedSecond)
	}

	third := createDraftRelease(t, service, itemID, "第三版")
	if _, err := service.Publish(ctx, third.ID, int64Ptr(1), testActor); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("stale pointer version must conflict, got %v", err)
	}
	pointer, err := repos.Pointers.Get(ctx, "dev", "platform")
	if err != nil {
		t.Fatalf("get pointer: %v", err)
	}
	if pointer.ActiveReleaseID != second.ID || pointer.Version != 2 {
		t.Fatalf("pointer must stay on second release: %+v", pointer)
	}
}

func TestRollbackCreatesNewRelease(t *testing.T) {
	service, repos, emitter := newReleaseService(t)
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "10s")

	target := createDraftRelease(t, service, itemID, "目标版本")
	publishDraft(t, service, target.ID)

	current := createDraftRelease(t, service, itemID, "当前版本")
	publishDraft(t, service, current.ID)

	rolled, err := service.Rollback(ctx, app.RollbackInput{
		TargetReleaseID: target.ID, Actor: testActor,
		Reason: "incident rollback drill",
	})
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if rolled.ID == target.ID || rolled.ID == current.ID {
		t.Fatalf("rollback must create a new release: %+v", rolled)
	}
	if rolled.Status != domain.ReleaseStatusActive || rolled.SnapshotHash != target.SnapshotHash {
		t.Fatalf("rolled release mismatch: %+v", rolled)
	}
	if rolled.BasedOnReleaseID == nil || *rolled.BasedOnReleaseID != target.ID {
		t.Fatalf("rollback based_on mismatch: %+v", rolled.BasedOnReleaseID)
	}
	if rolled.ReleaseNo != current.ReleaseNo+1 {
		t.Fatalf("rollback release_no = %d, want %d", rolled.ReleaseNo, current.ReleaseNo+1)
	}

	pointer, err := repos.Pointers.Get(ctx, "dev", "platform")
	if err != nil || pointer.ActiveReleaseID != rolled.ID || pointer.Version != 3 {
		t.Fatalf("pointer mismatch after rollback: %v %+v", err, pointer)
	}
	rolledCurrent, err := service.Get(ctx, current.ID)
	if err != nil || rolledCurrent.Status != domain.ReleaseStatusRolledBack {
		t.Fatalf("previous active must be rolled_back: %v %+v", err, rolledCurrent)
	}
	storedTarget, err := service.Get(ctx, target.ID)
	if err != nil || storedTarget.Status != domain.ReleaseStatusSuperseded {
		t.Fatalf("target must stay superseded: %v %+v", err, storedTarget)
	}

	items, err := service.ListItems(ctx, rolled.ID)
	if err != nil || len(items) != 1 || items[0].ValueHash != domain.HashValueJSON(jsonString("10s")) {
		t.Fatalf("rollback snapshot mismatch: %v %+v", err, items)
	}

	events := emitter.all()
	if last := events[len(events)-1]; last.Action != audit.ActionConfigReleaseRollback {
		t.Fatalf("unexpected last audit event: %+v", last)
	}

	if _, err := service.Rollback(ctx, app.RollbackInput{
		TargetReleaseID: rolled.ID, Actor: testActor,
		Reason: "should conflict",
	}); !errors.Is(err, apperr.ErrConflict) {
		t.Fatalf("rolling back to active release must conflict, got %v", err)
	}

	if _, err := service.Rollback(ctx, app.RollbackInput{
		TargetReleaseID: target.ID, Actor: testActor,
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("rollback without reason must be bad request, got %v", err)
	}
	if _, err := service.Rollback(ctx, app.RollbackInput{
		TargetReleaseID: target.ID, Actor: testActor,
		Reason: strings.Repeat("因", 501),
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("rollback reason over 500 characters must be bad request, got %v", err)
	}

	draft := createDraftRelease(t, service, itemID, "从未发布")
	if _, err := service.Rollback(ctx, app.RollbackInput{
		TargetReleaseID: draft.ID, Actor: testActor,
		Reason: "never published",
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("rolling back to never-published release must be bad request, got %v", err)
	}
}

func TestCancelRelease(t *testing.T) {
	service, repos, _ := newReleaseService(t)
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "10s")
	release := createDraftRelease(t, service, itemID, "待取消")

	if _, err := service.Cancel(ctx, release.ID, "  ", testActor); err == nil {
		t.Fatal("empty cancel reason must be rejected")
	}
	cancelled, err := service.Cancel(ctx, release.ID, "需求变更", testActor)
	if err != nil {
		t.Fatalf("cancel: %v", err)
	}
	if cancelled.Status != domain.ReleaseStatusCancelled {
		t.Fatalf("cancelled status = %s", cancelled.Status)
	}
	if _, err := service.Publish(ctx, release.ID, nil, testActor); err == nil {
		t.Fatal("cancelled release must not be published")
	}
	if _, err := service.Cancel(ctx, release.ID, "再次取消", testActor); err == nil {
		t.Fatal("cancelled release must not be cancelled twice")
	}
}

func TestListReleasesKeywordAndOwner(t *testing.T) {
	service, repos, _ := newReleaseService(t)
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "10s")
	first := createDraftRelease(t, service, itemID, "alpha-rollout")
	_ = createDraftRelease(t, service, itemID, "beta-hotfix")

	matched, total, err := service.List(ctx, domain.ReleaseListFilter{
		Env: first.Env, Namespace: first.Namespace, Keyword: "ALPHA",
	}, 10, 0)
	if err != nil || total != 1 || len(matched) != 1 || matched[0].ID != first.ID || matched[0].ItemCount != 1 {
		t.Fatalf("keyword filter: err=%v total=%d matched=%+v", err, total, matched)
	}
	owned, total, err := service.List(ctx, domain.ReleaseListFilter{
		Env: first.Env, Namespace: first.Namespace, Owner: testActor.SubjectID,
	}, 10, 0)
	if err != nil || total != 2 || len(owned) != 2 {
		t.Fatalf("owner filter: err=%v total=%d owned=%+v", err, total, owned)
	}
	none, total, err := service.List(ctx, domain.ReleaseListFilter{
		Env: first.Env, Namespace: first.Namespace, Owner: "nobody",
	}, 10, 0)
	if err != nil || total != 0 || len(none) != 0 {
		t.Fatalf("owner miss: err=%v total=%d none=%+v", err, total, none)
	}
}

func TestSnapshotHashIsOrderIndependent(t *testing.T) {
	items := []domain.ReleaseItem{
		{ReleaseID: 1, ItemID: 2, ItemVersion: 1, ConfigKey: "http.retries", ValueHash: domain.HashValueJSON(jsonString("3"))},
		{ReleaseID: 1, ItemID: 1, ItemVersion: 1, ConfigKey: "http.timeout", ValueHash: domain.HashValueJSON(jsonString("10s"))},
	}
	reversed := []domain.ReleaseItem{items[1], items[0]}
	if app.SnapshotHash(items) != app.SnapshotHash(reversed) {
		t.Fatal("snapshot hash must not depend on entry order")
	}

	changed := []domain.ReleaseItem{
		items[0],
		{ReleaseID: 1, ItemID: 1, ItemVersion: 2, ConfigKey: "http.timeout", ValueHash: domain.HashValueJSON(jsonString("20s"))},
	}
	if app.SnapshotHash(items) == app.SnapshotHash(changed) {
		t.Fatal("snapshot hash must change when item version changes")
	}
}

func TestPublishDryRunRejectsInvalidValue(t *testing.T) {
	service, repos, _ := newReleaseService(t)
	ctx := context.Background()
	// 直接播种非法枚举，绕过 CreateItem 校验，模拟脏数据进入快照。
	itemID := seedItem(t, repos, 2001, "log.level", "verbose")
	release := createDraftRelease(t, service, itemID, "脏值发布")
	_, err := service.Publish(ctx, release.ID, nil, testActor)
	if err == nil || !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("dry-run must reject invalid enum, got %v", err)
	}
	if _, getErr := repos.Pointers.Get(ctx, "dev", "platform"); !errors.Is(getErr, domain.ErrNotFound) {
		t.Fatalf("pointer must not advance after dry-run failure: %v", getErr)
	}
}

// TestCreateReleaseRejectsGradualStrategy 守护 M1「仅全量发布」的边界。
//
// 非 all 策略必须在校验阶段就被拒绝：M1 读路径只认 env+namespace 的生效指针，
// 若允许策略落库，客户端会全量拿到本该灰度的值，形成静默错配。
func TestCreateReleaseRejectsGradualStrategy(t *testing.T) {
	service, repos, _ := newReleaseService(t)
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "10s")

	for _, strategy := range []domain.ReleaseStrategy{
		domain.StrategyPercentage, domain.StrategyTenantList, domain.StrategyChannelList,
	} {
		_, err := service.CreateRelease(ctx, app.CreateReleaseInput{
			Env: "dev", Namespace: "platform", Name: "灰度发布", Strategy: strategy,
			TargetRuleJSON: `{"percentage":5000}`,
			Entries:        []app.SnapshotEntry{{ItemID: itemID, ItemVersion: 1}},
			Actor:          testActor,
		})
		if err == nil {
			t.Fatalf("strategy %q must be rejected in M1", strategy)
		}
		var apiErr *apperr.AppError
		if !errors.As(err, &apiErr) || apiErr.Code != apperr.CodeBadRequest {
			t.Fatalf("strategy %q must fail with bad request, got %v", strategy, err)
		}
	}

	// 全量策略仍然可用。
	if _, err := service.CreateRelease(ctx, app.CreateReleaseInput{
		Env: "dev", Namespace: "platform", Name: "全量发布", Strategy: domain.StrategyAll,
		Entries: []app.SnapshotEntry{{ItemID: itemID, ItemVersion: 1}}, Actor: testActor,
	}); err != nil {
		t.Fatalf("strategy=all must be accepted: %v", err)
	}
}

func TestCountDraftReleasesByEnv(t *testing.T) {
	service, repos, _ := newReleaseService(t)
	ctx := context.Background()
	itemID := seedItem(t, repos, 1001, "http.timeout", "10s")
	createDraftRelease(t, service, itemID, "仍是草稿")
	published := createDraftRelease(t, service, itemID, "即将发布")
	publishDraft(t, service, published.ID)

	total, err := service.CountByEnv(ctx, "dev", domain.ReleaseStatusDraft)
	if err != nil || total != 1 {
		t.Fatalf("draft count = %d, %v", total, err)
	}
	if _, err := service.CountByEnv(ctx, "nope", domain.ReleaseStatusDraft); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("invalid env: %v", err)
	}
}
