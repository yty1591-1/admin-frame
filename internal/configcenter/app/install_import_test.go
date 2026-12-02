package app_test

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/internal/configcenter/infrastructure/memory"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
)

func newImportService(t *testing.T, env string) *app.InstallService {
	t.Helper()
	t.Setenv("CONFIG_INSTALL_SETUP_TOKEN", "test-setup-token-32chars-xxxxxx")
	repos := memory.New()
	registry, err := spec.Platform()
	if err != nil {
		t.Fatalf("Platform: %v", err)
	}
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
		SetupTok: os.Getenv("CONFIG_INSTALL_SETUP_TOKEN"),
	})
	if err != nil {
		t.Fatalf("install: %v", err)
	}
	if _, err := install.EnsureState(context.Background(), env, domain.InstallPending); err != nil {
		t.Fatalf("ensure: %v", err)
	}
	return install
}

func TestImportValidatesEnvConstraints(t *testing.T) {
	install := newImportService(t, domain.EnvProd)
	actor := app.Actor{SubjectID: "system:setup-token", ActorType: "system", Channel: "admin"}
	result, err := install.Import(context.Background(), app.ImportInput{
		Env: domain.EnvProd, Actor: actor,
		Content: []byte(`
db:
  driver: memory
auth:
  mode: demo
log:
  level: info
  format: text
storage:
  driver: memory
`),
	})
	if err != nil {
		t.Fatalf("dry-run Import must not fail hard: %v", err)
	}
	if result.RejectedCount < 3 {
		t.Fatalf("expected multiple env rejections, got %+v", result.Rejected)
	}
	reasons := map[string]string{}
	for _, item := range result.Rejected {
		reasons[item.Key] = item.Reason
	}
	for _, key := range []string{"db.driver", "auth.mode", "log.format", "storage.driver"} {
		if reasons[key] != spec.ImportReasonEnvConstraint && reasons[key] != spec.ImportReasonValueInvalid {
			t.Fatalf("key %s reason=%q, want env_constraint", key, reasons[key])
		}
	}
}

func TestImportAcceptsProdBaseline(t *testing.T) {
	install := newImportService(t, domain.EnvProd)
	actor := app.Actor{SubjectID: "system:setup-token", ActorType: "system", Channel: "admin"}
	result, err := install.Import(context.Background(), app.ImportInput{
		Env: domain.EnvProd, Actor: actor,
		Content: []byte(`
db:
  driver: mysql
storage:
  driver: s3
  s3:
    bucket: app-prod
    region: cn-north-1
auth:
  mode: jwt
  jwt:
    alg: HS256
    issuer: admin-frame
    audience: ["admin","biz","c","worker","internal"]
redis:
  addr: redis:6379
idempotency:
  enabled: true
  required: true
  driver: redis
log:
  level: info
  format: json
`),
	})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	if result.RejectedCount != 0 {
		t.Fatalf("rejected=%+v", result.Rejected)
	}
	if result.AcceptedCount == 0 {
		t.Fatal("expected accepted keys")
	}
	if result.Values["platform"]["db.driver"] != "mysql" {
		t.Fatalf("values=%+v", result.Values)
	}
}

func TestImportRejectsUndeclaredAndExcluded(t *testing.T) {
	install := newImportService(t, domain.EnvLocal)
	actor := app.Actor{SubjectID: "system:setup-token", ActorType: "system", Channel: "admin"}
	result, err := install.Import(context.Background(), app.ImportInput{
		Env: domain.EnvLocal, Actor: actor,
		Content: []byte(`
db:
  dsn: "root:root@tcp(localhost:3306)/app"
  driver: memory
unknown:
  widget: true
auth:
  expected_channel: admin
`),
	})
	if err != nil {
		t.Fatalf("Import: %v", err)
	}
	byKey := map[string]string{}
	for _, item := range result.Rejected {
		byKey[item.Key] = item.Reason
	}
	if byKey["db.dsn"] != spec.ImportReasonExcluded {
		t.Fatalf("db.dsn reason=%q", byKey["db.dsn"])
	}
	if byKey["auth.expected_channel"] != spec.ImportReasonForbiddenOverlay {
		t.Fatalf("expected_channel reason=%q", byKey["auth.expected_channel"])
	}
	foundUndeclared := false
	for _, item := range result.Rejected {
		if item.Reason == spec.ImportReasonUndeclared {
			foundUndeclared = true
		}
	}
	if !foundUndeclared {
		t.Fatalf("want undeclared rejection, got %+v", result.Rejected)
	}
	if result.Values["platform"]["db.driver"] != "memory" {
		t.Fatalf("local should accept db.driver=memory, values=%+v rejected=%+v",
			result.Values, result.Rejected)
	}
}

func TestImportApplyRequiresLease(t *testing.T) {
	install := newImportService(t, domain.EnvLocal)
	actor := app.Actor{SubjectID: "system:setup-token", ActorType: "system", Channel: "admin"}
	_, err := install.Import(context.Background(), app.ImportInput{
		Env: domain.EnvLocal, Owner: "owner-a", Apply: true, Actor: actor,
		Content: []byte("db:\n  driver: memory\n"),
	})
	if err == nil {
		t.Fatal("apply without begin must fail")
	}
}
