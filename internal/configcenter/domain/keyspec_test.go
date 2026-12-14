package domain

import (
	"encoding/json"
	"math"
	"strings"
	"testing"
	"time"
)

func validDurationSpec() KeySpec {
	return KeySpec{
		Namespace:   "platform",
		Key:         "http.timeout",
		ValueType:   ValueTypeDuration,
		Default:     json.RawMessage(`"10s"`),
		Description: "HTTP 请求超时",
		Owner:       "team-platform",
		Reloadable:  true,
	}
}

func TestKeySpecReloadModeAndExpiresAt(t *testing.T) {
	t.Parallel()
	spec := validDurationSpec()
	if err := spec.Normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if err := spec.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	if spec.ReloadMode != ReloadHot || !spec.Reloadable {
		t.Fatalf("reloadable=true must normalize to hot, got mode=%q reloadable=%v",
			spec.ReloadMode, spec.Reloadable)
	}
	startup := validDurationSpec()
	startup.Reloadable = false
	startup.ReloadMode = ""
	if err := startup.Normalize(); err != nil {
		t.Fatalf("startup normalize: %v", err)
	}
	if startup.ReloadMode != ReloadStartup {
		t.Fatalf("want startup, got %q", startup.ReloadMode)
	}
	if startup.Group != "http" {
		t.Fatalf("default group = %q, want http", startup.Group)
	}
	grouped := validDurationSpec()
	grouped.Group = "  outbound  "
	if err := grouped.Normalize(); err != nil {
		t.Fatalf("grouped normalize: %v", err)
	}
	if grouped.Group != "outbound" {
		t.Fatalf("explicit group = %q", grouped.Group)
	}
	deep := validDurationSpec()
	deep.Key = "notification.channels.email.from"
	if err := deep.Normalize(); err != nil {
		t.Fatalf("deep normalize: %v", err)
	}
	if deep.Group != "notification.channels.email" {
		t.Fatalf("deep group = %q", deep.Group)
	}
	bad := validDurationSpec()
	bad.ReloadMode = "warm"
	if err := bad.Normalize(); err == nil {
		t.Fatal("invalid reload_mode must fail normalize")
	}
	disagree := validDurationSpec()
	disagree.ReloadMode = ReloadStartup
	disagree.Reloadable = true
	if err := disagree.Validate(); err == nil {
		t.Fatal("reload_mode/reloadable disagreement must fail")
	}
	expired := validDurationSpec()
	zero := time.Time{}
	expired.ExpiresAt = &zero
	if err := expired.Validate(); err == nil {
		t.Fatal("zero expires_at must fail")
	}
}

func TestKeySpecRelatedKeys(t *testing.T) {
	t.Parallel()
	ok := validDurationSpec()
	ok.Key = "notification.email.enabled"
	ok.ValueType = ValueTypeBool
	ok.Default = json.RawMessage(`false`)
	ok.RelatedKeys = []string{"smtp.host", "smtp.port"}
	if err := ok.Normalize(); err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if err := ok.Validate(); err != nil {
		t.Fatalf("bool related keys: %v", err)
	}
	self := ok
	self.RelatedKeys = []string{"notification.email.enabled"}
	if err := self.Validate(); err == nil {
		t.Fatal("self related key must fail")
	}
	dup := ok
	dup.RelatedKeys = []string{"smtp.host", "smtp.host"}
	if err := dup.Validate(); err == nil {
		t.Fatal("duplicate related key must fail")
	}
}

func TestKeySpecValidate(t *testing.T) {
	if err := validDurationSpec().Validate(); err != nil {
		t.Fatalf("valid key spec rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*KeySpec)
	}{
		{"invalid namespace", func(s *KeySpec) { s.Namespace = "-bad" }},
		{"invalid key", func(s *KeySpec) { s.Key = "HTTP" }},
		{"invalid type", func(s *KeySpec) { s.ValueType = "float" }},
		{"missing description", func(s *KeySpec) { s.Description = "" }},
		{"missing owner", func(s *KeySpec) { s.Owner = " " }},
		{"sensitive with default", func(s *KeySpec) { s.Sensitive = true }},
		{"required with default", func(s *KeySpec) { s.Required = true }},
		{"invalid default", func(s *KeySpec) { s.Default = json.RawMessage(`"ten seconds"`) }},
		{"enum on non string", func(s *KeySpec) { s.Enum = []string{"a"} }},
		{"related keys on duration", func(s *KeySpec) { s.RelatedKeys = []string{"http.retries"} }},
		{"min on non int", func(s *KeySpec) {
			minValue := int64(1)
			s.MinInt = &minValue
		}},
		{"pattern on non string", func(s *KeySpec) { s.Pattern = "^a$" }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			keySpec := validDurationSpec()
			tc.mutate(&keySpec)
			if err := keySpec.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestKeySpecValidateEnumAndRange(t *testing.T) {
	enumSpec := KeySpec{
		Namespace: "platform", Key: "log.level", ValueType: ValueTypeString,
		Default: json.RawMessage(`"info"`), Description: "日志级别", Owner: "team-platform",
		Enum: []string{"debug", "info", "warn"},
	}
	if err := enumSpec.Validate(); err != nil {
		t.Fatalf("valid enum spec rejected: %v", err)
	}

	badDefault := enumSpec
	badDefault.Default = json.RawMessage(`"trace"`)
	if err := badDefault.Validate(); err == nil {
		t.Fatal("default outside enum must be rejected")
	}

	dupEnum := enumSpec
	dupEnum.Enum = []string{"info", "info"}
	if err := dupEnum.Validate(); err == nil {
		t.Fatal("duplicate enum value must be rejected")
	}

	minValue, maxValue := int64(1), int64(10)
	intSpec := KeySpec{
		Namespace: "platform", Key: "http.retries", ValueType: ValueTypeInt,
		Default: json.RawMessage(`3`), Description: "重试次数", Owner: "team-platform",
		MinInt: &minValue, MaxInt: &maxValue,
	}
	if err := intSpec.Validate(); err != nil {
		t.Fatalf("valid int spec rejected: %v", err)
	}

	inverted := intSpec
	low, high := int64(10), int64(1)
	inverted.MinInt, inverted.MaxInt = &low, &high
	if err := inverted.Validate(); err == nil {
		t.Fatal("min > max must be rejected")
	}

	outOfRange := intSpec
	outOfRange.Default = json.RawMessage(`99`)
	if err := outOfRange.Validate(); err == nil {
		t.Fatal("default outside range must be rejected")
	}

	patternSpec := KeySpec{
		Namespace: "platform", Key: "http.host", ValueType: ValueTypeString,
		Default: json.RawMessage(`"api.example.com"`), Description: "上游主机", Owner: "team-platform",
		Pattern: `^[a-z0-9.]+$`,
	}
	if err := patternSpec.Validate(); err != nil {
		t.Fatalf("valid pattern spec rejected: %v", err)
	}
	badPattern := patternSpec
	badPattern.Pattern = "(["
	if err := badPattern.Validate(); err == nil {
		t.Fatal("invalid pattern must be rejected")
	}
	nonMatching := patternSpec
	nonMatching.Default = json.RawMessage(`"API.EXAMPLE.COM"`)
	if err := nonMatching.Validate(); err == nil {
		t.Fatal("default not matching pattern must be rejected")
	}
}

func TestKeySpecValidateValue(t *testing.T) {
	minValue, maxValue := int64(1), int64(10)
	intSpec := KeySpec{Namespace: "platform", Key: "http.retries", ValueType: ValueTypeInt,
		Description: "重试次数", Owner: "team", MinInt: &minValue, MaxInt: &maxValue}
	enumSpec := KeySpec{Namespace: "platform", Key: "log.level", ValueType: ValueTypeString,
		Description: "日志级别", Owner: "team", Enum: []string{"info", "warn"}}
	patternSpec := KeySpec{Namespace: "platform", Key: "http.host", ValueType: ValueTypeString,
		Description: "主机", Owner: "team", Pattern: `^[a-z.]+$`}
	boolSpec := KeySpec{Namespace: "platform", Key: "feature.on", ValueType: ValueTypeBool,
		Description: "开关", Owner: "team"}
	jsonSpec := KeySpec{Namespace: "platform", Key: "limits.json", ValueType: ValueTypeJSON,
		Description: "限制", Owner: "team"}
	minNumber, maxNumber := 0.0, 1.0
	numberSpec := KeySpec{Namespace: "platform", Key: "sampling.ratio", ValueType: ValueTypeNumber,
		Description: "采样比例", Owner: "team", MinNumber: &minNumber, MaxNumber: &maxNumber}
	if err := numberSpec.Validate(); err != nil {
		t.Fatalf("valid number spec rejected: %v", err)
	}
	nan := math.NaN()
	invalidBounds := numberSpec
	invalidBounds.MinNumber = &nan
	if err := invalidBounds.Validate(); err == nil {
		t.Fatal("non-finite number bound must be rejected")
	}

	if err := intSpec.ValidateValue(nil); err != nil {
		t.Fatalf("empty value must be allowed: %v", err)
	}
	if err := intSpec.ValidateValue(json.RawMessage(`5`)); err != nil {
		t.Fatalf("valid int rejected: %v", err)
	}
	if err := intSpec.ValidateValue(json.RawMessage(`"5"`)); err == nil {
		t.Fatal("JSON string must be rejected for int")
	}
	if err := intSpec.ValidateValue(json.RawMessage(`x`)); err == nil {
		t.Fatal("non-integer must be rejected")
	}
	if err := intSpec.ValidateValue(json.RawMessage(`0`)); err == nil {
		t.Fatal("below-min must be rejected")
	}
	if err := intSpec.ValidateValue(json.RawMessage(`11`)); err == nil {
		t.Fatal("above-max must be rejected")
	}

	if err := enumSpec.ValidateValue(json.RawMessage(`"warn"`)); err != nil {
		t.Fatalf("enum member rejected: %v", err)
	}
	if err := enumSpec.ValidateValue(json.RawMessage(`"debug"`)); err == nil {
		t.Fatal("non-member must be rejected")
	}

	if err := patternSpec.ValidateValue(json.RawMessage(`"api.example"`)); err != nil {
		t.Fatalf("pattern match rejected: %v", err)
	}
	if err := patternSpec.ValidateValue(json.RawMessage(`"API.example"`)); err == nil {
		t.Fatal("pattern mismatch must be rejected")
	}

	for _, raw := range []string{`0`, `0.25`, `1`} {
		if err := numberSpec.ValidateValue(json.RawMessage(raw)); err != nil {
			t.Errorf("valid number %s rejected: %v", raw, err)
		}
	}
	for _, raw := range []string{`-0.1`, `1.1`, `"NaN"`, `"bad"`, `true`} {
		if err := numberSpec.ValidateValue(json.RawMessage(raw)); err == nil {
			t.Errorf("invalid number %s accepted", raw)
		}
	}

	if err := boolSpec.ValidateValue(json.RawMessage(`true`)); err != nil {
		t.Fatalf("valid bool rejected: %v", err)
	}
	if err := boolSpec.ValidateValue(json.RawMessage(`"yes"`)); err == nil {
		t.Fatal("invalid bool must be rejected")
	}

	if err := jsonSpec.ValidateValue(json.RawMessage(`{"a":1}`)); err != nil {
		t.Fatalf("valid json rejected: %v", err)
	}
	if err := jsonSpec.ValidateValue(json.RawMessage(`{`)); err == nil {
		t.Fatal("invalid json must be rejected")
	}

	sensitive := KeySpec{Namespace: "platform", Key: "smtp.password", ValueType: ValueTypeString,
		Description: "SMTP 口令", Owner: "team", Sensitive: true}
	if err := sensitive.ValidateValue(json.RawMessage(`"secret"`)); err == nil {
		t.Fatal("sensitive value must be rejected in M1")
	}
}

func TestKeySpecValidateValueArrayUnique(t *testing.T) {
	spec := KeySpec{
		Namespace: "platform", Key: "auth.jwt.audience",
		ValueType: ValueTypeArray, ElementType: ValueTypeString, UniqueItems: true,
		Description: "aud", Owner: "platform",
	}
	if err := spec.ValidateValue(json.RawMessage(`["a","a"]`)); err == nil {
		t.Fatal("expected unique violation")
	}
	if err := spec.ValidateValue(json.RawMessage(`["a","b"]`)); err != nil {
		t.Fatal(err)
	}
}

func TestKeySpecValidateRejectsIncompleteComposite(t *testing.T) {
	t.Parallel()
	base := func() KeySpec {
		return KeySpec{
			Namespace: "platform", Key: "demo.composite",
			Description: "复合声明", Owner: "team-platform",
		}
	}
	neg := -1
	minHigh, maxLow := 5, 1

	cases := []struct {
		name   string
		mutate func(*KeySpec)
	}{
		{"array missing element_type", func(s *KeySpec) {
			s.ValueType = ValueTypeArray
		}},
		{"array element_type json", func(s *KeySpec) {
			s.ValueType = ValueTypeArray
			s.ElementType = ValueTypeJSON
		}},
		{"array element_type nested array", func(s *KeySpec) {
			s.ValueType = ValueTypeArray
			s.ElementType = ValueTypeArray
		}},
		{"map missing map_value_type", func(s *KeySpec) {
			s.ValueType = ValueTypeMap
		}},
		{"map map_value_type object", func(s *KeySpec) {
			s.ValueType = ValueTypeMap
			s.MapValueType = ValueTypeObject
		}},
		{"object empty fields", func(s *KeySpec) {
			s.ValueType = ValueTypeObject
		}},
		{"object empty field name", func(s *KeySpec) {
			s.ValueType = ValueTypeObject
			s.ObjectFields = []ObjectField{{Name: " ", ValueType: ValueTypeString}}
		}},
		{"object duplicate field name", func(s *KeySpec) {
			s.ValueType = ValueTypeObject
			s.ObjectFields = []ObjectField{
				{Name: "host", ValueType: ValueTypeString},
				{Name: "host", ValueType: ValueTypeInt},
			}
		}},
		{"object nested array field", func(s *KeySpec) {
			s.ValueType = ValueTypeObject
			s.ObjectFields = []ObjectField{{Name: "items", ValueType: ValueTypeArray}}
		}},
		{"object nested map field", func(s *KeySpec) {
			s.ValueType = ValueTypeObject
			s.ObjectFields = []ObjectField{{Name: "meta", ValueType: ValueTypeMap}}
		}},
		{"object nested object field", func(s *KeySpec) {
			s.ValueType = ValueTypeObject
			s.ObjectFields = []ObjectField{{Name: "nested", ValueType: ValueTypeObject}}
		}},
		{"min_items negative", func(s *KeySpec) {
			s.ValueType = ValueTypeArray
			s.ElementType = ValueTypeString
			s.MinItems = &neg
		}},
		{"max_items negative", func(s *KeySpec) {
			s.ValueType = ValueTypeArray
			s.ElementType = ValueTypeString
			s.MaxItems = &neg
		}},
		{"min_items exceeds max_items", func(s *KeySpec) {
			s.ValueType = ValueTypeArray
			s.ElementType = ValueTypeString
			s.MinItems, s.MaxItems = &minHigh, &maxLow
		}},
		{"min_keys negative", func(s *KeySpec) {
			s.ValueType = ValueTypeMap
			s.MapValueType = ValueTypeString
			s.MinKeys = &neg
		}},
		{"min_keys exceeds max_keys", func(s *KeySpec) {
			s.ValueType = ValueTypeMap
			s.MapValueType = ValueTypeString
			s.MinKeys, s.MaxKeys = &minHigh, &maxLow
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			spec := base()
			tc.mutate(&spec)
			if err := spec.Validate(); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}

	okArray := base()
	okArray.ValueType = ValueTypeArray
	okArray.ElementType = ValueTypeString
	okArray.Default = json.RawMessage(`["a"]`)
	if err := okArray.Validate(); err != nil {
		t.Fatalf("valid array spec rejected: %v", err)
	}
	okMap := base()
	okMap.ValueType = ValueTypeMap
	okMap.MapValueType = ValueTypeInt
	okMap.Default = json.RawMessage(`{"k":1}`)
	if err := okMap.Validate(); err != nil {
		t.Fatalf("valid map spec rejected: %v", err)
	}
	okObj := base()
	okObj.ValueType = ValueTypeObject
	okObj.ObjectFields = []ObjectField{
		{Name: "host", ValueType: ValueTypeString, Required: true},
		{Name: "port", ValueType: ValueTypeInt, Required: true},
	}
	okObj.Default = json.RawMessage(`{"host":"h","port":1}`)
	if err := okObj.Validate(); err != nil {
		t.Fatalf("valid object spec rejected: %v", err)
	}
}

func TestKeySpecValidateValueMapAndObject(t *testing.T) {
	mapSpec := KeySpec{
		Namespace: "identity", Key: "identity.scim.group_role_map",
		ValueType: ValueTypeMap, MapValueType: ValueTypeString,
		Description: "map", Owner: "identity",
	}
	if err := mapSpec.ValidateValue(json.RawMessage(`{"":"x"}`)); err == nil {
		t.Fatal("empty key")
	}
	obj := KeySpec{
		Namespace: "test", Key: "demo.object",
		ValueType: ValueTypeObject,
		ObjectFields: []ObjectField{
			{Name: "host", ValueType: ValueTypeString, Required: true},
			{Name: "port", ValueType: ValueTypeInt, Required: true},
		},
		Description: "obj", Owner: "test",
	}
	if err := obj.ValidateValue(json.RawMessage(`{"host":"h"}`)); err == nil {
		t.Fatal("missing port")
	}
	if err := obj.ValidateValue(json.RawMessage(`{"host":"h","port":1}`)); err != nil {
		t.Fatal(err)
	}
}

func TestNumberSpecRejectsNonFiniteBounds(t *testing.T) {
	nan := math.NaN()
	spec := validDurationSpec()
	spec.Key = "sampling.ratio"
	spec.ValueType = ValueTypeNumber
	spec.Default = json.RawMessage(`0.5`)
	spec.MinNumber = &nan
	if err := spec.Validate(); err == nil {
		t.Fatal("non-finite number bound must be rejected")
	}
}

func TestKeySpecValidationJSON(t *testing.T) {
	spec := KeySpec{Namespace: "platform", Key: "http.retries", ValueType: ValueTypeInt,
		Description: "重试次数", Owner: "team"}
	if got := spec.ValidationJSON(); got != "" {
		t.Fatalf("spec without rules must produce empty JSON, got %q", got)
	}

	minValue, maxValue := int64(1), int64(10)
	spec.MinInt, spec.MaxInt = &minValue, &maxValue
	raw := spec.ValidationJSON()
	if !strings.Contains(raw, `"min":1`) || !strings.Contains(raw, `"max":10`) {
		t.Fatalf("validation json missing range: %s", raw)
	}

	enumSpec := KeySpec{Namespace: "platform", Key: "log.level", ValueType: ValueTypeString,
		Description: "日志级别", Owner: "team", Enum: []string{"info", "warn"}, Pattern: `^[a-z]+$`}
	raw = enumSpec.ValidationJSON()
	if !strings.Contains(raw, `"enum":["info","warn"]`) || !strings.Contains(raw, `"pattern"`) {
		t.Fatalf("validation json missing enum/pattern: %s", raw)
	}
}
