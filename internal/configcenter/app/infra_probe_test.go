package app_test

import (
	"context"
	"testing"

	"github.com/admin-frame/admin-frame/internal/configcenter/app"
	"github.com/admin-frame/admin-frame/internal/configcenter/spec"
)

func TestRunInfraProbesSkipsDisabled(t *testing.T) {
	t.Parallel()
	results := app.RunInfraProbes(context.Background(), app.ProbeInput{
		Env: "dev",
		Values: map[string]string{
			"db.driver":                          "memory",
			"redis.addr":                         "",
			"storage.driver":                     "memory",
			"async.enabled":                      "false",
			"notification.channels.email.driver": "memory",
		},
	})
	if len(results) != 0 {
		t.Fatalf("disabled infra must skip probes, got %#v", results)
	}
}

func TestRunInfraProbesSMTPMissingSecret(t *testing.T) {
	t.Parallel()
	results := app.RunInfraProbes(context.Background(), app.ProbeInput{
		Env: "dev",
		Values: map[string]string{
			"notification.channels.email.driver":    "smtp",
			"notification.channels.email.smtp.host": "smtp.example.com",
			"notification.channels.email.smtp.auth": "plain",
		},
	})
	if len(results) != 1 || results[0].Reason != spec.GapReasonSecretMissing {
		t.Fatalf("want secret_missing for smtp password, got %#v", results)
	}
}

func TestRepairableProbeRefsDropsDeployEnv(t *testing.T) {
	t.Parallel()
	refs := app.RepairableProbeRefs([]app.ProbeResult{
		{Ref: "platform/db.dsn", Reason: spec.GapReasonDeployEnvMissing},
		{Ref: "platform/redis.addr", Reason: spec.GapReasonConnectivityFailed},
	})
	if len(refs) != 1 || refs[0] != "platform/redis.addr" {
		t.Fatalf("got %v", refs)
	}
}

func TestRunInfraProbesLocalStorageUsesDeployRoot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	results := app.RunInfraProbes(context.Background(), app.ProbeInput{
		Env: "prod",
		Values: map[string]string{
			"db.driver":                          "memory",
			"storage.driver":                     "local",
			"storage.local.root":                 dir,
			"async.enabled":                      "false",
			"notification.channels.email.driver": "memory",
		},
	})
	if len(results) != 0 {
		t.Fatalf("local storage with deploy root must pass, got %#v", results)
	}
}

func TestRunInfraProbesRedisRequiredMissingAddr(t *testing.T) {
	t.Parallel()
	results := app.RunInfraProbes(context.Background(), app.ProbeInput{
		Env: "prod",
		Values: map[string]string{
			"db.driver":                          "memory",
			"storage.driver":                     "memory",
			"idempotency.driver":                 "redis",
			"async.enabled":                      "false",
			"notification.channels.email.driver": "memory",
		},
	})
	if len(results) != 1 || results[0].Ref != "platform/redis.addr" ||
		results[0].Reason != spec.GapReasonMissingInSnapshot {
		t.Fatalf("want missing redis.addr, got %#v", results)
	}
}

// TestProbeResultsToGapsCarriesDetail 保证探测失败原因能透到安装态响应：
// 没有 detail 时，WRONGPASS 也会显示成「platform/redis.addr 未满足」，运维会
// 反复改地址而不是改配套口令（ADR-0018 安装期探测）。
func TestProbeResultsToGapsCarriesDetail(t *testing.T) {
	t.Parallel()
	gaps := app.ProbeResultsToGaps([]app.ProbeResult{{
		Ref:    spec.NamespacePlatform + "/redis.addr",
		Reason: spec.GapReasonConnectivityFailed,
		Detail: "WRONGPASS invalid username-password pair or user is disabled.",
	}})
	if len(gaps) != 1 {
		t.Fatalf("want 1 gap, got %#v", gaps)
	}
	if gaps[0].Namespace != spec.NamespacePlatform || gaps[0].Key != "redis.addr" {
		t.Fatalf("unexpected ref: %#v", gaps[0])
	}
	if gaps[0].Reason != spec.GapReasonConnectivityFailed ||
		gaps[0].Detail != "WRONGPASS invalid username-password pair or user is disabled." {
		t.Fatalf("detail not propagated: %#v", gaps[0])
	}
}
