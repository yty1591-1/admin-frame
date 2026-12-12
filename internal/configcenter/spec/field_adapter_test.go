package spec

import (
	"encoding/json"
	"testing"

	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func TestAdaptFieldMapsCompositeConstraints(t *testing.T) {
	t.Parallel()

	arrayField := configspec.Field{
		Namespace: "platform", Key: "auth.jwt.audience",
		ValueType: configspec.ValueTypeArray, ElementType: configspec.ValueTypeString,
		UniqueItems: true, Required: true,
		Description: "aud", Owner: "team-platform",
	}
	adaptedArray := adaptField(arrayField)
	if adaptedArray.ValueType != "array" ||
		adaptedArray.ElementType != "string" ||
		!adaptedArray.UniqueItems ||
		!adaptedArray.Required {
		t.Fatalf("array adapt mismatch: %+v", adaptedArray)
	}

	mapField := configspec.Field{
		Namespace: "identity", Key: "identity.scim.group_role_map",
		ValueType: configspec.ValueTypeMap, MapValueType: configspec.ValueTypeString,
		Default: json.RawMessage(`{}`), Description: "map", Owner: "team-identity",
	}
	adaptedMap := adaptField(mapField)
	if adaptedMap.ValueType != "map" || adaptedMap.MapValueType != "string" {
		t.Fatalf("map adapt mismatch: %+v", adaptedMap)
	}

	objectField := configspec.Field{
		Namespace: "test", Key: "demo.endpoint",
		ValueType: configspec.ValueTypeObject,
		ObjectFields: []configspec.ObjectField{
			{Name: "host", ValueType: configspec.ValueTypeString, Required: true, Pattern: `^[a-z.]+$`},
			{Name: "port", ValueType: configspec.ValueTypeInt, Required: true},
		},
		Default:     json.RawMessage(`{"host":"h","port":1}`),
		Description: "测试 object 夹具", Owner: "team-test",
	}
	adaptedObj := adaptField(objectField)
	if adaptedObj.ValueType != "object" || len(adaptedObj.ObjectFields) != 2 {
		t.Fatalf("object adapt mismatch: %+v", adaptedObj)
	}
	if adaptedObj.ObjectFields[0].Name != "host" ||
		adaptedObj.ObjectFields[0].Pattern != `^[a-z.]+$` ||
		!adaptedObj.ObjectFields[0].Required {
		t.Fatalf("object field adapt mismatch: %+v", adaptedObj.ObjectFields[0])
	}
}
