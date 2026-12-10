package rest

import (
	"bytes"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

func TestReadRotateRequestJSONRequiresSource(t *testing.T) {
	request := httptest.NewRequest(http.MethodPost, "/config/v1/secrets/1/rotate",
		strings.NewReader(`{"plaintext":"abc","reason":"rotate"}`))
	request.Header.Set("Content-Type", "application/json")
	if _, err := readRotateRequest(request); !errors.Is(err, apperr.ErrBadRequest) {
		t.Fatalf("missing source = %v", err)
	}
}

func TestReadRotateFileKeepsNameAndBody(t *testing.T) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	if err := writer.WriteField("source", "file"); err != nil {
		t.Fatal(err)
	}
	if err := writer.WriteField("reason", "upload credential"); err != nil {
		t.Fatal(err)
	}
	part, err := writer.CreateFormFile("file", `..\cred.json`)
	if err != nil {
		t.Fatal(err)
	}
	payload := `{"type":"service_account","project_id":"demo"}`
	if _, err := part.Write([]byte(payload)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/config/v1/secrets/1/rotate", &body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	got, err := readRotateRequest(request)
	if err != nil {
		t.Fatalf("read file: %v", err)
	}
	if got.Source != "file" || got.Plaintext != payload || got.Reason != "upload credential" || got.FileName != "cred.json" {
		t.Fatalf("rotate file = %+v", got)
	}
}
