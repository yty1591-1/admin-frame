package configjson_test

import (
	"bytes"
	"encoding/json"
	"testing"

	"github.com/admin-frame/admin-frame/pkg/configjson"
)

func TestCanonicalObjectKeyOrder(t *testing.T) {
	got, err := configjson.Canonical(json.RawMessage(`{"b":1,"a":2}`))
	if err != nil {
		t.Fatal(err)
	}
	want := []byte(`{"a":2,"b":1}`)
	if !bytes.Equal(got, want) {
		t.Fatalf("got %s want %s", got, want)
	}
}

func TestHashStableForReorderedObject(t *testing.T) {
	h1, err := configjson.Hash(json.RawMessage(`{"z":true,"a":1}`))
	if err != nil {
		t.Fatal(err)
	}
	h2, err := configjson.Hash(json.RawMessage(`{"a":1,"z":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if h1 != h2 {
		t.Fatalf("hash mismatch %s vs %s", h1, h2)
	}
}
