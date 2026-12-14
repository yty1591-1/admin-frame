package app_test

import (
	"context"
	"errors"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

func TestCountItemsByEnv(t *testing.T) {
	service, repos, _ := newItemService(t)
	ctx := context.Background()
	value := jsonString("30s")
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "http.timeout", Value: &value, Actor: testActor,
	}); err != nil {
		t.Fatalf("create timeout: %v", err)
	}
	level := jsonString("info")
	if _, err := service.CreateItem(ctx, app.CreateItemInput{
		Env: "dev", Namespace: "platform", Key: "log.level", Value: &level, Actor: testActor,
	}); err != nil {
		t.Fatalf("create level: %v", err)
	}
	if err := repos.Items.Create(ctx, domain.Item{
		ID: 9001, Env: "dev", Namespace: "iam", Key: "session.ttl",
		ValueType: domain.ValueTypeString, Owner: "team-iam", Status: domain.ItemStatusActive,
		Version: 1, CreatedBy: "admin-1", UpdatedBy: "admin-1", CreatedAt: testNow, UpdatedAt: testNow,
	}); err != nil {
		t.Fatalf("seed iam item: %v", err)
	}
	if err := repos.Items.Create(ctx, domain.Item{
		ID: 9002, Env: "prod", Namespace: "platform", Key: "http.timeout",
		ValueType: domain.ValueTypeString, Owner: "team-platform", Status: domain.ItemStatusActive,
		Version: 1, CreatedBy: "admin-1", UpdatedBy: "admin-1", CreatedAt: testNow, UpdatedAt: testNow,
	}); err != nil {
		t.Fatalf("seed prod item: %v", err)
	}

	total, err := service.CountByEnv(ctx, "dev")
	if err != nil || total != 3 {
		t.Fatalf("dev count = %d, %v", total, err)
	}
	prod, err := service.CountByEnv(ctx, "prod")
	if err != nil || prod != 1 {
		t.Fatalf("prod count = %d, %v", prod, err)
	}
	if _, err := service.CountByEnv(ctx, "nope"); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("invalid env: %v", err)
	}
}
