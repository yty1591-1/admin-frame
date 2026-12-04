package domain

import "testing"

func TestBuiltinDeviceModelsAreValidAndDistinct(t *testing.T) {
	models := BuiltinDeviceModels()
	if len(models) != 3 {
		t.Fatalf("len=%d", len(models))
	}
	seen := map[string]struct{}{}
	wantNames := map[string]string{
		"Q21": "四足导盲",
		"Q31": "四足展示",
		"Q41": "四足消防",
	}
	for _, model := range models {
		if err := model.Validate(); err != nil {
			t.Fatalf("Validate(%+v)=%v", model, err)
		}
		if !model.Allocatable() {
			t.Fatalf("model %s should be allocatable", model.Code)
		}
		if _, dup := seen[model.Code]; dup {
			t.Fatalf("duplicate code %s", model.Code)
		}
		seen[model.Code] = struct{}{}
		if wantNames[model.Code] != model.Name {
			t.Fatalf("name for %s = %q", model.Code, model.Name)
		}
	}
}
