package signing

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	jwtv5 "github.com/golang-jwt/jwt/v5"

	"github.com/admin-frame/admin-frame/pkg/jwt"
)

func TestEdDSASignerAndJWKS(t *testing.T) {
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewEdDSASigner(private, "ed-key-1")
	if err != nil {
		t.Fatal(err)
	}
	value, err := signer.Sign(jwt.Claims{Issuer: "platform", Audience: []string{"robot-1"}, Subject: "operator", NotBefore: time.Unix(100, 0), ExpiresAt: time.Unix(200, 0), ID: "jti", Extra: map[string]any{"scope": []string{"state.read"}, "cnf": map[string]any{"jkt": strings.Repeat("A", 43)}}})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := jwtv5.Parse(value, func(token *jwtv5.Token) (any, error) {
		if token.Header["kid"] != "ed-key-1" {
			t.Fatalf("kid=%v", token.Header["kid"])
		}
		return public, nil
	}, jwtv5.WithTimeFunc(func() time.Time { return time.Unix(150, 0) }))
	if err != nil || !parsed.Valid {
		t.Fatalf("parse valid=%v err=%v", parsed != nil && parsed.Valid, err)
	}
	jwks, err := PublicEdDSAJWKS(public, "ed-key-1")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Keys []map[string]string `json:"keys"`
	}
	if err := json.Unmarshal([]byte(jwks), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Keys) != 1 || doc.Keys[0]["crv"] != "Ed25519" || doc.Keys[0]["x"] != base64.RawURLEncoding.EncodeToString(public) {
		t.Fatalf("jwks=%s", jwks)
	}
	if _, exists := doc.Keys[0]["d"]; exists {
		t.Fatal("private material in JWKS")
	}
}
