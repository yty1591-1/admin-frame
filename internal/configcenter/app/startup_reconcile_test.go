package app_test

import (
	"context"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
)

func TestMarkStartupReadyAfterBaseline(t *testing.T) {
	registry, err := spec.Platform()
	if err != nil {
		t.Fatalf("platform: %v", err)
	}
	repos := memory.New()
	emitter := &fakeEmitter{}
	ids := newIDs()
	options := app.Options{Service: "config-api", Now: func() time.Time { return testNow }}
	bootstrap, err := app.NewBootstrapService(repos.Items, repos.Releases, repos.Pointers,
		registry, emitter, ids, options)
	if err != nil {
		t.Fatalf("bootstrap: %v", err)
	}
	install, err := app.NewInstallService(app.InstallServiceConfig{
		Install: repos.Install, Pointers: repos.Pointers, Bootstrap: bootstrap,
		Specs: registry, Emitter: emitter, IDs: ids, Options: options,
		SetupTok: "test-setup-token-32chars-xxxxxx",
	})
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	ctx := context.Background()
	env := domain.EnvDev
	if _, err := install.EnsureState(ctx, env, domain.InstallPending); err != nil {
		t.Fatalf("ensure: %v", err)
	}

	if _, err := install.MarkStartupReady(ctx, env); err == nil {
		t.Fatal("expected missing pointer failure before baseline")
	}

	for _, namespace := range registry.Namespaces() {
		if _, err := bootstrap.EnsureBaseline(ctx, app.BootstrapInput{
			Env: env, Namespace: namespace, Actor: testActor,
		}); err != nil {
			t.Fatalf("baseline %s: %v", namespace, err)
		}
	}

	ready, err := install.MarkStartupReady(ctx, env)
	if err != nil {
		t.Fatalf("mark ready: %v", err)
	}
	if ready.Status != domain.InstallReady || ready.CompletedAt == nil {
		t.Fatalf("ready=%+v", ready)
	}

	again, err := install.MarkStartupReady(ctx, env)
	if err != nil {
		t.Fatalf("idempotent mark: %v", err)
	}
	if again.Version != ready.Version {
		t.Fatalf("ready must be idempotent: first=%d second=%d", ready.Version, again.Version)
	}
}
