package rest_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
	"github.com/admin-frame/admin-frame/internal/configcenter/transport/rest"
	kekenv "github.com/admin-frame/admin-frame/pkg/envelope"
	"github.com/admin-frame/admin-frame/pkg/pagination"
)

func TestOverviewRequiresSecretService(t *testing.T) {
	fixture := newFixture(t)
	recorder := httptest.NewRecorder()
	fixture.handler.Overview(recorder, httptest.NewRequest(http.MethodGet, "/config/v1/overview?env=dev", http.NoBody))
	if recorder.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
}

func TestOverview(t *testing.T) {
	repos := memory.New()
	registry := spec.NewRegistry()
	registry.MustRegister(domain.KeySpec{
		Namespace: "platform", Key: "http.timeout", ValueType: domain.ValueTypeDuration,
		Default: json.RawMessage(`"10s"`), Description: "HTTP 超时", Owner: "team-platform",
	})
	ids := &seqIDs{next: 100}
	items, err := app.NewItemService(repos.Items, registry, quietEmitter{}, ids, app.Options{Service: "admin-api"})
	if err != nil {
		t.Fatalf("item service: %v", err)
	}
	releases, err := app.NewReleaseService(repos.Items, repos.Releases, repos.Pointers, quietEmitter{}, ids,
		app.Options{Service: "admin-api"})
	if err != nil {
		t.Fatalf("release service: %v", err)
	}
	key := make([]byte, 32)
	for i := range key {
		key[i] = 0x42
	}
	kek, err := kekenv.NewLocalKEK(key, "local/test")
	if err != nil {
		t.Fatalf("kek: %v", err)
	}
	secretRepos := memory.NewSecrets()
	secrets, err := app.NewSecretService(secretRepos.Secrets, secretRepos.Grants, secretRepos.Access, kek,
		quietEmitter{}, ids, app.Options{Service: "admin-api"})
	if err != nil {
		t.Fatalf("secret service: %v", err)
	}
	handler, err := rest.NewHandler(rest.HandlerConfig{
		Items: items, Releases: releases, Secrets: secrets, Specs: registry,
		PageLimits: pagination.Config{DefaultPageSize: 20, MaxPageSize: 100},
	})
	if err != nil {
		t.Fatalf("handler: %v", err)
	}

	ctx := context.Background()
	actor := app.Actor{SubjectID: "admin-1", Channel: "admin", TraceID: "trace-overview"}
	value := json.RawMessage(`"10s"`)
	item, err := items.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: &value, Actor: actor,
	})
	if err != nil {
		t.Fatalf("create item: %v", err)
	}
	if _, err := releases.CreateRelease(ctx, app.CreateReleaseInput{
		Env: "dev", Namespace: "platform", Name: "草稿", Strategy: domain.StrategyAll,
		Entries: []app.SnapshotEntry{{ItemID: item.ID, ItemVersion: 1}}, Actor: actor,
	}); err != nil {
		t.Fatalf("create release: %v", err)
	}
	if _, err := secrets.CreateSecret(ctx, app.CreateSecretInput{
		Env: "dev", Namespace: "platform", Name: "platform.demo.hmac_key",
		Owner: "team-platform", Plaintext: "overview-secret-value", Actor: actor,
	}); err != nil {
		t.Fatalf("create secret: %v", err)
	}

	missing := httptest.NewRecorder()
	handler.Overview(missing, httptest.NewRequest(http.MethodGet, "/config/v1/overview", http.NoBody))
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("missing env status = %d, body = %s", missing.Code, missing.Body.String())
	}

	recorder := httptest.NewRecorder()
	handler.Overview(recorder, httptest.NewRequest(http.MethodGet, "/config/v1/overview?env=dev", http.NoBody))
	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", recorder.Code, recorder.Body.String())
	}
	env := decodeEnvelope(t, recorder)
	var data struct {
		ItemTotal       int `json:"item_total"`
		Namespaces      int `json:"namespaces"`
		ActiveSecrets   int `json:"active_secrets"`
		PendingReleases int `json:"pending_releases"`
	}
	if err := json.Unmarshal(env.Data, &data); err != nil {
		t.Fatalf("decode overview: %v", err)
	}
	if data.ItemTotal != 1 || data.Namespaces != 1 || data.ActiveSecrets != 1 || data.PendingReleases != 1 {
		t.Fatalf("overview = %+v", data)
	}
}
