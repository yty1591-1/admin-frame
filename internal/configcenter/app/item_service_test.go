package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
	"github.com/admin-frame/admin-frame/internal/shared/audit"
)

var testActor = app.Actor{SubjectID: "admin-1", ActorType: "user", Channel: "admin", TraceID: "trace-1"}

func TestCreateItemWithValue(t *testing.T) {
	service, repos, emitter := newItemService(t)
	ctx := context.Background()
	value := jsonString("30s")

	item, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: &value, Actor: testActor,
	})
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	if item.CurrentVersion != 1 || item.Version != 1 || item.ValueType != domain.ValueTypeDuration {
		t.Fatalf("item head mismatch: %+v", item)
	}
	if item.Owner != "team-platform" || item.Description != "HTTP 超时" {
		t.Fatalf("spec defaults not applied: %+v", item)
	}

	stored, err := repos.Items.GetByKey(ctx, "dev", "platform", "http.timeout")
	if err != nil || stored.CurrentVersion != 1 {
		t.Fatalf("stored item mismatch: %v %+v", err, stored)
	}
	versions, total, err := repos.Items.ListVersions(ctx, item.ID, 10, 0)
	wantJSON := jsonString("30s")
	if err != nil || total != 1 || string(versions[0].ValueJSON) != string(wantJSON) {
		t.Fatalf("versions mismatch: %v total=%d %+v", err, total, versions)
	}
	if versions[0].ValueHash != domain.HashValueJSON(wantJSON) {
		t.Fatalf("value hash mismatch: %s", versions[0].ValueHash)
	}

	events := emitter.all()
	if len(events) != 1 || events[0].Action != audit.ActionConfigItemCreate ||
		events[0].ResourceID != "dev/platform/http.timeout" || events[0].Reason != "create" ||
		events[0].Attrs["resource_path"] != "dev/platform/http.timeout" {
		t.Fatalf("unexpected audit events: %+v", events)
	}
}

type stubNamer struct {
	name string
	err  error
}

func (s stubNamer) DisplayName(context.Context, string) (string, error) {
	return s.name, s.err
}

func TestCreateItemSnapshotsDisplayName(t *testing.T) {
	repos := memory.New()
	emitter := &fakeEmitter{}
	service, err := app.NewItemService(repos.Items, testSpecs(t), emitter, newIDs(), app.Options{
		Service: "admin-api", Now: func() time.Time { return testNow },
		DisplayNamer: stubNamer{name: "配置管理员"},
	})
	if err != nil {
		t.Fatalf("new item service: %v", err)
	}
	value := jsonString("30s")
	if _, err := service.CreateItem(context.Background(), app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: &value, Actor: testActor,
	}); err != nil {
		t.Fatalf("create item: %v", err)
	}
	events := emitter.all()
	if len(events) != 1 || events[0].ActorName != "配置管理员" {
		t.Fatalf("actor name snapshot: %+v", events)
	}

	failing := &fakeEmitter{}
	denied, err := app.NewItemService(repos.Items, testSpecs(t), failing, newIDs(), app.Options{
		Service: "admin-api", Now: func() time.Time { return testNow },
		DisplayNamer: stubNamer{err: errors.New("identity down")},
	})
	if err != nil {
		t.Fatalf("new item service: %v", err)
	}
	level := jsonString("info")
	if _, err := denied.CreateItem(context.Background(), app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "log.level", Value: &level, Actor: testActor,
	}); err == nil {
		t.Fatal("display name lookup failure must fail the write")
	}
}

func TestCreateItemRejectsUndeclaredAndInvalid(t *testing.T) {
	service, _, _ := newItemService(t)
	ctx := context.Background()

	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.unknown", Actor: testActor,
	}); err == nil {
		t.Fatal("undeclared key must be rejected")
	}

	invalidEnum := jsonString("trace")
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "log.level", Value: &invalidEnum, Actor: testActor,
	}); err == nil {
		t.Fatal("enum violation must be rejected")
	}

	outOfRange := json.RawMessage(`99`)
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.retries", Value: &outOfRange, Actor: testActor,
	}); err == nil {
		t.Fatal("range violation must be rejected")
	}

	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Actor: app.Actor{},
	}); err == nil {
		t.Fatal("missing actor must be rejected")
	}
}

func TestCreateItemSensitive(t *testing.T) {
	service, repos, _ := newItemService(t)
	ctx := context.Background()

	item, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "smtp.password", Actor: testActor,
	})
	if err != nil {
		t.Fatalf("sensitive item metadata should be created without value: %v", err)
	}
	if !item.Sensitive || item.CurrentVersion != 0 {
		t.Fatalf("sensitive item mismatch: %+v", item)
	}

	secret := jsonString("p@ssw0rd")
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "smtp.password", Value: &secret, Actor: testActor,
	}); err == nil {
		t.Fatal("sensitive value must be rejected in M1")
	}

	if _, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "smtp.password", Value: secret, Actor: testActor,
	}); err == nil {
		t.Fatal("sensitive value update must be rejected in M1")
	}

	if _, _, err := repos.Items.ListVersions(ctx, item.ID, 10, 0); err != nil {
		t.Fatalf("list versions: %v", err)
	}
}

func TestUpdateValueAppendsVersionAndUsesCAS(t *testing.T) {
	service, repos, emitter := newItemService(t)
	ctx := context.Background()

	first := jsonString("10s")
	item, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: &first, Actor: testActor,
	})
	if err != nil {
		t.Fatalf("create item: %v", err)
	}

	updated, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: jsonString("20s"),
		ChangeSummary: "调大超时", Actor: testActor,
	})
	if err != nil {
		t.Fatalf("update value: %v", err)
	}
	if updated.CurrentVersion != 2 || updated.Version != 2 {
		t.Fatalf("item version mismatch: %+v", updated)
	}

	versions, total, err := repos.Items.ListVersions(ctx, item.ID, 10, 0)
	if err != nil || total != 2 {
		t.Fatalf("versions mismatch: %v total=%d", err, total)
	}
	if string(versions[1].ValueJSON) != string(jsonString("20s")) || versions[1].ChangeSummary != "调大超时" {
		t.Fatalf("version 2 mismatch: %+v", versions[1])
	}

	// 陈旧版本号：追加版本后 CAS 失败。
	stale := item.Version
	if _, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: jsonString("30s"),
		ExpectedVersion: &stale, Actor: testActor,
	}); err == nil {
		t.Fatal("stale expected version must fail")
	}

	events := emitter.all()
	if len(events) != 2 {
		t.Fatalf("expected 2 audit events, got %d", len(events))
	}
	if events[1].Reason != "update_value" {
		t.Fatalf("unexpected audit reason: %s", events[1].Reason)
	}
	if _, ok := events[1].Attrs["value_hash"]; !ok {
		t.Fatal("audit must record value hash instead of raw value")
	}
	if _, ok := events[1].Attrs["value"]; ok {
		t.Fatal("audit must not record raw config value")
	}
}

func TestTransitionItemStateMachine(t *testing.T) {
	service, _, emitter := newItemService(t)
	ctx := context.Background()
	value := jsonString("10s")
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: &value, Actor: testActor,
	}); err != nil {
		t.Fatalf("create item: %v", err)
	}

	activated, err := service.Transition(ctx, app.TransitionInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout",
		To: domain.ItemStatusActive, Actor: testActor,
	})
	if err != nil || activated.Status != domain.ItemStatusActive {
		t.Fatalf("activate: %v %+v", err, activated)
	}

	if _, err := service.Transition(ctx, app.TransitionInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout",
		To: domain.ItemStatusArchived, Actor: testActor,
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("archive without reason must be bad request, got %v", err)
	}

	archived, err := service.Transition(ctx, app.TransitionInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout",
		To: domain.ItemStatusArchived, Reason: "不再使用", Actor: testActor,
	})
	if err != nil || archived.Status != domain.ItemStatusArchived {
		t.Fatalf("archive: %v %+v", err, archived)
	}
	events := emitter.all()
	last := events[len(events)-1]
	if last.Action != audit.ActionConfigItemArchive || last.Attrs["resource_path"] != "dev/platform/http.timeout" {
		t.Fatalf("archive audit: %+v", last)
	}

	if _, err := service.Transition(ctx, app.TransitionInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout",
		To: domain.ItemStatusActive, Actor: testActor,
	}); err == nil {
		t.Fatal("archived item must be terminal")
	}

	if _, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: jsonString("40s"), Actor: testActor,
	}); err == nil {
		t.Fatal("archived item must not accept new values")
	}
}

func TestSwitchRequiresRelatedKeys(t *testing.T) {
	t.Parallel()
	repos := memory.New()
	registry := spec.NewRegistry()
	registry.MustRegister(
		domain.KeySpec{
			Namespace: "platform", Key: "notification.email.enabled", ValueType: domain.ValueTypeBool,
			Default: json.RawMessage(`false`), Description: "启用邮件", Owner: "team-platform",
			RelatedKeys: []string{"smtp.host", "smtp.port"},
		},
		domain.KeySpec{
			Namespace: "platform", Key: "smtp.host", ValueType: domain.ValueTypeString,
			Description: "SMTP 主机", Owner: "team-platform",
		},
		domain.KeySpec{
			Namespace: "platform", Key: "smtp.port", ValueType: domain.ValueTypeString,
			Description: "SMTP 端口", Owner: "team-platform",
		},
	)
	service, err := app.NewItemService(repos.Items, registry, &fakeEmitter{}, newIDs(),
		app.Options{Service: "admin-api", Now: func() time.Time { return testNow }})
	if err != nil {
		t.Fatalf("new item service: %v", err)
	}
	ctx := context.Background()

	on := json.RawMessage(`true`)
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "notification.email.enabled", Value: &on, Actor: testActor,
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("switch true without related keys must be bad request, got %v", err)
	}
	off := json.RawMessage(`false`)
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "notification.email.enabled", Value: &off, Actor: testActor,
	}); err != nil {
		t.Fatalf("switch false: %v", err)
	}

	host := jsonString("smtp.example")
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "smtp.host", Value: &host, Actor: testActor,
	}); err != nil {
		t.Fatalf("create host: %v", err)
	}
	if _, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "notification.email.enabled", Value: json.RawMessage(`true`), Actor: testActor,
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("missing port must be bad request, got %v", err)
	}
	port := jsonString("25")
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "smtp.port", Value: &port, Actor: testActor,
	}); err != nil {
		t.Fatalf("create port: %v", err)
	}
	if _, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "notification.email.enabled", Value: json.RawMessage(`true`), Actor: testActor,
	}); err != nil {
		t.Fatalf("turn on: %v", err)
	}

	if _, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "smtp.host", Value: jsonString("   "), Actor: testActor,
	}); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("blank related key must be bad request, got %v", err)
	}
	if _, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "notification.email.enabled", Value: json.RawMessage(`false`), Actor: testActor,
	}); err != nil {
		t.Fatalf("turn off: %v", err)
	}
	if _, err := service.UpdateValue(ctx, app.UpdateValueInput{
		Env: "dev", Namespace: "platform", Key: "smtp.host", Value: jsonString(""), Actor: testActor,
	}); err != nil {
		t.Fatalf("clear host after switch off: %v", err)
	}
}
