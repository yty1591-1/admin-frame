package config_test

import (
	"testing"

	tenantconfig "github.com/admin-frame/admin-frame/internal/tenant/config"
	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func TestFieldSpecsCoverTenantRetentionKeys(t *testing.T) {
	fields := tenantconfig.FieldSpecs()
	byKey := map[string]configspec.Field{}
	for _, field := range fields {
		if field.Namespace != "tenant" {
			t.Fatalf("field %q namespace=%q, want tenant", field.Key, field.Namespace)
		}
		if field.Owner != "team-tenant" {
			t.Fatalf("field %q owner=%q", field.Key, field.Owner)
		}
		if _, dup := byKey[field.Key]; dup {
			t.Fatalf("duplicate tenant field %q", field.Key)
		}
		byKey[field.Key] = field
	}

	want := []string{
		"tenant.retention.hold_days",
		"tenant.retention.export_days",
		"tenant.retention.purge_batch_size",
		"tenant.retention.dry_run",
	}
	if len(byKey) != len(want) {
		t.Fatalf("field count=%d, want %d", len(byKey), len(want))
	}
	for _, key := range want {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing tenant field %q", key)
		}
	}

	hold := byKey["tenant.retention.hold_days"]
	if hold.ValueType != configspec.ValueTypeInt || string(hold.Default) != "0" {
		t.Fatalf("hold_days=%+v", hold)
	}
	if hold.MinInt == nil || *hold.MinInt != 0 {
		t.Fatalf("hold_days MinInt=%v", hold.MinInt)
	}
	if string(byKey["tenant.retention.dry_run"].Default) != "false" {
		t.Fatalf("dry_run default=%s", byKey["tenant.retention.dry_run"].Default)
	}
}
