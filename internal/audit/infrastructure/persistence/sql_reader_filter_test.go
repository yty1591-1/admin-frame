package persistence

import (
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/audit/domain"
)

func TestBuildWhereAddsPrefixKeywordAndName(t *testing.T) {
	reader := &SQLReader{}
	where, args := reader.buildWhere(domain.Filter{
		From:            time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:              time.Date(2026, 1, 8, 0, 0, 0, 0, time.UTC),
		ActionPrefix:    "config.",
		ResourceKeyword: "R-10",
		ActorName:       "运维",
	})
	if !strings.Contains(where, `action LIKE ? ESCAPE`) {
		t.Fatalf("missing action prefix: %s", where)
	}
	if !strings.Contains(where, `JSON_EXTRACT(attrs, '$.resource_path')`) {
		t.Fatalf("missing resource path match: %s", where)
	}
	if !strings.Contains(where, "LOWER(actor_name) = LOWER(?)") {
		t.Fatalf("missing actor name match: %s", where)
	}
	if len(args) != 6 || args[2] != "config.%" || args[3] != "R-10" || args[4] != "R-10" || args[5] != "运维" {
		t.Fatalf("args = %#v", args)
	}

	escaped, _ := reader.buildWhere(domain.Filter{
		From:         time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:           time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		ActionPrefix: `config_a%`,
	})
	if escaped == "" {
		t.Fatal("empty where")
	}
	_, escapedArgs := reader.buildWhere(domain.Filter{
		From:         time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC),
		To:           time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC),
		ActionPrefix: `config_a%`,
	})
	if escapedArgs[2] != `config\_a\%%` {
		t.Fatalf("escaped prefix = %v", escapedArgs[2])
	}
}
