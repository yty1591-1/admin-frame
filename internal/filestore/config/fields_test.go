package config_test

import (
	"testing"

	filestoreconfig "github.com/admin-frame/admin-frame/internal/filestore/config"
	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func TestFieldSpecsCoverFilestoreKeys(t *testing.T) {
	fields := filestoreconfig.FieldSpecs()
	byKey := map[string]configspec.Field{}
	for _, field := range fields {
		if field.Namespace != "filestore" {
			t.Fatalf("field %q namespace=%q, want filestore", field.Key, field.Namespace)
		}
		if field.Owner != "team-platform" {
			t.Fatalf("field %q owner=%q", field.Key, field.Owner)
		}
		if _, dup := byKey[field.Key]; dup {
			t.Fatalf("duplicate filestore field %q", field.Key)
		}
		byKey[field.Key] = field
	}

	required := []string{
		"filestore.enabled", "filestore.bucket", "filestore.max_file_bytes",
		"filestore.single_put_max_bytes", "filestore.part_size_bytes",
		"filestore.multipart_ttl", "filestore.ticket_ttl", "filestore.download_ttl",
		"filestore.trash_retention_days", "filestore.quota_enforced",
		"filestore.sweep.batch_size", "filestore.sweep.interval",
		"filestore.allowed_categories",
	}
	if len(byKey) != len(required) {
		t.Fatalf("field count=%d, want %d", len(byKey), len(required))
	}
	for _, key := range required {
		if _, ok := byKey[key]; !ok {
			t.Fatalf("missing filestore field %q", key)
		}
	}

	bucket := byKey["filestore.bucket"]
	if len(bucket.Default) != 0 || bucket.NoDefaultReason == "" {
		t.Fatalf("filestore.bucket must declare no shared default, got %+v", bucket)
	}
	if byKey["filestore.enabled"].Reloadable {
		t.Fatal("filestore.enabled must stay startup-only")
	}
	if !byKey["filestore.max_file_bytes"].Reloadable {
		t.Fatal("filestore.max_file_bytes must be reloadable")
	}
	categories := byKey["filestore.allowed_categories"]
	if categories.Reloadable {
		t.Fatal("filestore.allowed_categories must stay startup-only")
	}
	if categories.ValueType != configspec.ValueTypeArray ||
		categories.ElementType != configspec.ValueTypeString ||
		!categories.UniqueItems {
		t.Fatalf("allowed_categories must be array<string> unique, got type=%s element=%s unique=%v",
			categories.ValueType, categories.ElementType, categories.UniqueItems)
	}
	if got := string(byKey["filestore.quota_enforced"].Default); got != "true" {
		t.Fatalf("quota_enforced default=%s", got)
	}
}
