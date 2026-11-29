package s3

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	awscfg "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

// newTestStore 构造带静态凭证的 Store（不发任何网络请求）。
//
// PresignPostObject 是纯本地签名：SDK 不调用网络，只需凭证与 region。
func newTestStore(t *testing.T) *Store {
	t.Helper()
	ctx := context.Background()
	cfg, err := awscfg.LoadDefaultConfig(ctx,
		awscfg.WithRegion("us-east-1"),
		awscfg.WithCredentialsProvider(credentials.NewStaticCredentialsProvider("AKID", "SECRET", "")),
	)
	if err != nil {
		t.Fatalf("load config: %v", err)
	}
	client := s3.NewFromConfig(cfg)
	return &Store{
		client:   client,
		presign:  s3.NewPresignClient(client),
		bucket:   "demo-bucket",
		maxBytes: 32 << 20,
		putTTL:   15 * time.Minute,
		getTTL:   15 * time.Minute,
	}
}

// TestSignPostPolicyFields POLICY-02：S3 表单字段必须齐全且 key 正确。
func TestSignPostPolicyFields(t *testing.T) {
	s := newTestStore(t)
	policy, err := s.SignPostPolicy(context.Background(), "a/b.pdf", storage.PostPolicyOptions{
		ContentType: "application/pdf",
		MinBytes:    1,
		MaxBytes:    1 << 20,
	})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}
	if policy.URL == "" {
		t.Fatal("URL empty")
	}
	if policy.FileField != "file" {
		t.Fatalf("FileField = %q", policy.FileField)
	}
	for _, f := range []string{"key", "policy", "X-Amz-Signature", "X-Amz-Credential", "X-Amz-Algorithm"} {
		if policy.Fields[f] == "" {
			t.Fatalf("missing field %q in %v", f, policy.Fields)
		}
	}
	if policy.Fields["key"] != "a/b.pdf" {
		t.Fatalf("key = %q", policy.Fields["key"])
	}
	if !policy.ExpiresAt.After(time.Now()) {
		t.Fatalf("ExpiresAt = %v, want future", policy.ExpiresAt)
	}
}

// TestSignPostPolicyContentLengthRange POLICY-02：条件必须编码进 policy。
func TestSignPostPolicyContentLengthRange(t *testing.T) {
	s := newTestStore(t)
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{
		MinBytes: 3,
		MaxBytes: 8192,
	})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(policy.Fields["policy"])
	if err != nil {
		t.Fatalf("policy not base64: %v", err)
	}

	var doc struct {
		Expiration string `json:"expiration"`
		Conditions []any  `json:"conditions"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("policy not JSON: %v", err)
	}
	if doc.Expiration == "" {
		t.Fatal("expiration missing")
	}

	found := false
	for _, c := range doc.Conditions {
		arr, ok := c.([]any)
		if !ok || len(arr) != 3 || arr[0] != "content-length-range" {
			continue
		}
		found = true
		if lo, _ := arr[1].(float64); int64(lo) != 3 {
			t.Fatalf("min = %v, want 3", arr[1])
		}
		if hi, _ := arr[2].(float64); int64(hi) != 8192 {
			t.Fatalf("max = %v, want 8192", arr[2])
		}
	}
	if !found {
		t.Fatalf("content-length-range missing in conditions: %v", doc.Conditions)
	}
}

// TestSignPostPolicyLocksContentType Content-Type 必须作为精确条件，防止绕过类型白名单。
func TestSignPostPolicyLocksContentType(t *testing.T) {
	s := newTestStore(t)
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{
		ContentType: "text/plain",
		MaxBytes:    64,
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
		m, ok := c.(map[string]any)
		if !ok {
			continue
		}
		if v, ok := m["Content-Type"]; ok && v == "text/plain" {
			found = true
		}
	}
	if !found {
		t.Fatalf("Content-Type not locked in conditions: %v", doc.Conditions)
	}
}

// TestSignPostPolicyNoLimitOmitsRange 不设上限时不得写入大小条件。
func TestSignPostPolicyNoLimitOmitsRange(t *testing.T) {
	s := newTestStore(t)
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}
	raw, _ := base64.StdEncoding.DecodeString(policy.Fields["policy"])
	if strings.Contains(string(raw), "content-length-range") {
		t.Fatalf("policy should not constrain size: %s", raw)
	}
}

func TestSignPostPolicyRejectsInvalidKey(t *testing.T) {
	s := newTestStore(t)
	if _, err := s.SignPostPolicy(context.Background(), "../escape", storage.PostPolicyOptions{}); err == nil {
		t.Fatal("expected ErrInvalidKey")
	}
}
