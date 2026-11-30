package signing

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	jwtv5 "github.com/golang-jwt/jwt/v5"

	"github.com/admin-frame/admin-frame/pkg/jwt"
)

func TestES256SignerEmitsKidAndRobotClaims(t *testing.T) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewES256Signer(key, "robot-key-v1")
	if err != nil {
		t.Fatal(err)
	}
	tokenString, err := signer.Sign(jwt.Claims{
		Issuer: "platform", Audience: []string{"robot-1"}, Subject: "operator-1",
		NotBefore: time.Unix(100, 0), ExpiresAt: time.Unix(200, 0), ID: "jti-1",
		Extra: map[string]any{"scope": []string{"state.subscribe"}, "cnf": map[string]any{"jkt": strings.Repeat("A", 43)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := jwtv5.Parse(tokenString, func(token *jwtv5.Token) (any, error) {
		if token.Method != jwtv5.SigningMethodES256 {
			t.Fatalf("method = %v", token.Method)
		}
		if token.Header["kid"] != "robot-key-v1" {
			t.Fatalf("kid = %v", token.Header["kid"])
		}
		return &key.PublicKey, nil
	}, jwtv5.WithTimeFunc(func() time.Time { return time.Unix(150, 0) }))
	if err != nil || !parsed.Valid {
		t.Fatalf("parse token: valid=%v err=%v", parsed != nil && parsed.Valid, err)
	}
	parts := strings.Split(tokenString, ".")
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		t.Fatal(err)
	}
	var claims map[string]any
	if err := json.Unmarshal(payload, &claims); err != nil {
		t.Fatal(err)
	}
	if claims["aud"] != "robot-1" || claims["jti"] != "jti-1" {
		t.Fatalf("claims = %#v", claims)
	}
	if _, ok := claims["scope"].([]any); !ok {
		t.Fatalf("scope is not array: %#v", claims["scope"])
	}
	if _, ok := claims["cnf"].(map[string]any); !ok {
		t.Fatalf("cnf is not object: %#v", claims["cnf"])
	}
}

func TestES256SignerRejectsInvalidClaimsAndKey(t *testing.T) {
	if _, err := NewES256Signer(nil, "kid"); err == nil {
		t.Fatal("expected nil key rejection")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := NewES256Signer(key, "kid")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := signer.Sign(jwt.Claims{}); err == nil {
		t.Fatal("expected incomplete claims rejection")
	}
}
