package obs

import (
	"context"
	"encoding/base64"
	"strings"
	"testing"
	"time"

	hwobs "github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

func newTestStore(bucket, region, endpoint string) *Store {
	client, err := hwobs.New("AKID", "SECRET", endpoint)
	if err != nil {
		panic(err)
	}
	return &Store{
		client:   client,
		bucket:   bucket,
		region:   region,
		endpoint: endpoint,
		putTTL:   15 * time.Minute,
		getTTL:   15 * time.Minute,
	}
}

// TestSignPostPolicyFields POLICY-02：OBS 用官方 CreateBrowserBasedSignature。
func TestSignPostPolicyFields(t *testing.T) {
	s := newTestStore("demo-bucket", "cn-north-4", "https://obs.cn-north-4.myhuaweicloud.com")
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
	for _, f := range []string{"key", "policy"} {
		if policy.Fields[f] == "" {
			t.Fatalf("missing field %q in %v", f, policy.Fields)
		}
	}
	if policy.Fields["key"] != "a/b.pdf" {
		t.Fatalf("key = %q", policy.Fields["key"])
	}
}

// TestSignPostPolicyContentLengthRange POLICY-02：RangeParams 必须进 policy。
func TestSignPostPolicyContentLengthRange(t *testing.T) {
	s := newTestStore("demo-bucket", "cn-north-4", "https://obs.cn-north-4.myhuaweicloud.com")
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{
		MinBytes: 7,
		MaxBytes: 2048,
	})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}
	raw, err := base64.StdEncoding.DecodeString(policy.Fields["policy"])
	if err != nil {
		t.Fatalf("policy not base64: %v", err)
	}
	text := string(raw)
	if !strings.Contains(text, "content-length-range") {
		t.Fatalf("policy missing content-length-range: %s", text)
	}
	// 上下界必须是我们传入的值，不能被 SDK 默认值覆盖。
	if !strings.Contains(text, "7") || !strings.Contains(text, "2048") {
		t.Fatalf("policy bounds wrong: %s", text)
	}
}

// TestSignPostPolicyNoLimitOmitsRange 不设上限时不得写入 range 条件。
func TestSignPostPolicyNoLimitOmitsRange(t *testing.T) {
	s := newTestStore("demo-bucket", "cn-north-4", "https://obs.cn-north-4.myhuaweicloud.com")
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
	s := newTestStore("demo-bucket", "cn-north-4", "https://obs.cn-north-4.myhuaweicloud.com")
	if _, err := s.SignPostPolicy(context.Background(), "../escape", storage.PostPolicyOptions{}); err == nil {
		t.Fatal("expected ErrInvalidKey")
	}
}
