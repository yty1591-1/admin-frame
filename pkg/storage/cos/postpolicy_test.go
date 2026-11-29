package cos

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // 与被测代码保持一致，协议规定
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"time"

	tencentcos "github.com/tencentyun/cos-go-sdk-v5"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

func newTestStore(ak, sk, bucket, region string) *Store {
	return &Store{
		client: &tencentcos.Client{BaseURL: &tencentcos.BaseURL{}},
		bucket: bucket,
		region: region,
		ak:     ak,
		sk:     sk,
		putTTL: 15 * time.Minute,
		getTTL: 15 * time.Minute,
	}
}

// TestSignPostPolicyFields POLICY-02：COS 的字段名与 S3/OSS 不同，需逐一确认。
func TestSignPostPolicyFields(t *testing.T) {
	s := newTestStore("AKID", "SECRET", "demo-1250000000", "ap-guangzhou")
	policy, err := s.SignPostPolicy(context.Background(), "a/b.pdf", storage.PostPolicyOptions{
		ContentType: "application/pdf",
		MaxBytes:    1 << 20,
	})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}
	for _, f := range []string{"key", "policy", "q-sign-algorithm", "q-ak", "q-key-time", "q-signature"} {
		if policy.Fields[f] == "" {
			t.Fatalf("missing field %q in %v", f, policy.Fields)
		}
	}
	if policy.Fields["q-sign-algorithm"] != "sha1" {
		t.Fatalf("q-sign-algorithm = %q", policy.Fields["q-sign-algorithm"])
	}
	if policy.Fields["key"] != "a/b.pdf" {
		t.Fatalf("key = %q", policy.Fields["key"])
	}
	// q-key-time 必须是 "start;end" 且两端都是 Unix 秒
	parts := strings.Split(policy.Fields["q-key-time"], ";")
	if len(parts) != 2 {
		t.Fatalf("q-key-time = %q, want start;end", policy.Fields["q-key-time"])
	}
}

// TestSignPostPolicySignature POLICY-06：独立重算 HMAC-SHA1，验证算法一致。
func TestSignPostPolicySignature(t *testing.T) {
	const sk = "SECRET"
	s := newTestStore("AKID", sk, "demo-1250000000", "ap-guangzhou")
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{MaxBytes: 1024})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}

	mac := hmac.New(sha1.New, []byte(sk))
	mac.Write([]byte(policy.Fields["policy"]))
	want := hex.EncodeToString(mac.Sum(nil))
	if got := policy.Fields["q-signature"]; got != want {
		t.Fatalf("signature mismatch: got %s want %s", got, want)
	}

	// policy 必须是合法 JSON 且带 expiration
	raw, err := base64.StdEncoding.DecodeString(policy.Fields["policy"])
	if err != nil {
		t.Fatalf("policy not base64: %v", err)
	}
	var doc cosPostPolicyDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("policy not JSON: %v", err)
	}
	if doc.Expiration == "" {
		t.Fatal("expiration missing")
	}
}

// TestSignPostPolicyContentLengthRange POLICY-02。
func TestSignPostPolicyContentLengthRange(t *testing.T) {
	s := newTestStore("AKID", "SECRET", "demo-1250000000", "ap-guangzhou")
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{
		MinBytes: 5,
		MaxBytes: 4096,
	})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}
	raw, _ := base64.StdEncoding.DecodeString(policy.Fields["policy"])
	var doc struct {
		Conditions []any `json:"conditions"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	found := false
	for _, c := range doc.Conditions {
		arr, ok := c.([]any)
		if !ok || len(arr) != 3 || arr[0] != "content-length-range" {
			continue
		}
		found = true
		if lo, _ := arr[1].(float64); int64(lo) != 5 {
			t.Fatalf("min = %v", arr[1])
		}
		if hi, _ := arr[2].(float64); int64(hi) != 4096 {
			t.Fatalf("max = %v", arr[2])
		}
	}
	if !found {
		t.Fatalf("content-length-range missing: %v", doc.Conditions)
	}
}

func TestSignPostPolicyRequiresCredentials(t *testing.T) {
	s := newTestStore("", "", "demo-1250000000", "ap-guangzhou")
	if _, err := s.SignPostPolicy(context.Background(), "k", storage.PostPolicyOptions{}); err == nil {
		t.Fatal("expected error when credentials are missing")
	}
}

func TestSignPostPolicyRejectsInvalidKey(t *testing.T) {
	s := newTestStore("AKID", "SECRET", "demo-1250000000", "ap-guangzhou")
	if _, err := s.SignPostPolicy(context.Background(), "../escape", storage.PostPolicyOptions{}); err == nil {
		t.Fatal("expected ErrInvalidKey")
	}
}
