package config_test

import (
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/pkg/config"
)

func TestFlatDocumentYAMLAndJSON(t *testing.T) {
	yamlDoc := []byte(`
db:
  driver: mysql
auth:
  mode: jwt
  jwt:
    audience: ["admin","biz"]
`)
	flat, err := config.FlatDocument(yamlDoc)
	if err != nil {
		t.Fatalf("FlatDocument(yaml): %v", err)
	}
	if flat["db.driver"] != "mysql" || flat["auth.mode"] != "jwt" {
		t.Fatalf("unexpected flat: %+v", flat)
	}
	if flat["auth.jwt.audience"] != `["admin","biz"]` {
		t.Fatalf("audience = %q", flat["auth.jwt.audience"])
	}

	jsonDoc := []byte(`{"log":{"level":"info","format":"json"}}`)
	flat, err = config.FlatDocument(jsonDoc)
	if err != nil {
		t.Fatalf("FlatDocument(json): %v", err)
	}
	if flat["log.level"] != "info" || flat["log.format"] != "json" {
		t.Fatalf("unexpected json flat: %+v", flat)
	}
}

func TestFlatDocumentRejectsIncludeAndOversize(t *testing.T) {
	if _, err := config.FlatDocument([]byte("include:\n  - other.yaml\nlog:\n  level: info\n")); err == nil {
		t.Fatal("include must be rejected")
	}
	huge := []byte("{" + strings.Repeat(`"k":"v",`, 20000) + `"x":"y"}`)
	if len(huge) <= config.MaxFlatDocumentBytes {
		huge = append(huge, make([]byte, config.MaxFlatDocumentBytes+1-len(huge))...)
	}
	if _, err := config.FlatDocument(huge); err == nil {
		t.Fatal("oversized document must be rejected")
	}
}
