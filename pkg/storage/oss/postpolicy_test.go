package oss

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // 与被测代码保持一致，协议规定
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
	"time"

	alioss "github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

// newTestStore 构造仅含签名所需字段的 Store。
//
// SignPostPolicy 是纯计算（不触碰 client），但 ready() 会校验 client，
// 因此这里放一个零值 client 占位——签名路径不会调用它。
func newTestStore(ak, sk, bucket, region string) *Store {
	return &Store{
		client: &alioss.Client{},
		bucket: bucket,
		region: region,
		ak:     ak,
		sk:     sk,
		putTTL: 15 * time.Minute,
		getTTL: 15 * time.Minute,
	}
}

// TestSignPostPolicyFields POLICY-02：必填字段齐全，key 与请求一致。
func TestSignPostPolicyFields(t *testing.T) {
	s := newTestStore("AKID", "SECRET", "demo-bucket", "cn-hangzhou")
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
	for _, f := range []string{"key", "policy", "OSSAccessKeyId", "signature"} {
		if policy.Fields[f] == "" {
			t.Fatalf("missing field %q in %v", f, policy.Fields)
		}
	}
	if policy.Fields["key"] != "a/b.pdf" {
		t.Fatalf("key = %q", policy.Fields["key"])
	}
	if policy.Fields["OSSAccessKeyId"] != "AKID" {
		t.Fatalf("OSSAccessKeyId = %q", policy.Fields["OSSAccessKeyId"])
	}
	if !strings.Contains(policy.URL, "demo-bucket") {
		t.Fatalf("URL = %q, want bucket host", policy.URL)
	}
}

// TestSignPostPolicySignature POLICY-06：用固定 policy 重算签名，必须与实现一致。
//
// 这里独立解出 policy 文档后重算 HMAC-SHA1，验证的不是「能跑」，
// 而是「签名算法与我们理解的一致」——policy 被篡改时签名必然不匹配。
func TestSignPostPolicySignature(t *testing.T) {
	const sk = "SECRET"
	s := newTestStore("AKID", sk, "demo-bucket", "cn-hangzhou")
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{
		MaxBytes: 1024,
	})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}

	raw, err := base64.StdEncoding.DecodeString(policy.Fields["policy"])
	if err != nil {
		t.Fatalf("policy is not base64: %v", err)
	}
	var doc ossPostPolicyDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("policy is not JSON: %v", err)
	}
	if doc.Expiration == "" {
		t.Fatal("expiration missing")
	}

	mac := hmac.New(sha1.New, []byte(sk))
	mac.Write([]byte(policy.Fields["policy"]))
	want := base64.StdEncoding.EncodeToString(mac.Sum(nil))
	if got := policy.Fields["signature"]; got != want {
		t.Fatalf("signature mismatch: got %s want %s", got, want)
	}
}

// TestSignPostPolicyContentLengthRange POLICY-02：content-length-range 必须进 policy。
func TestSignPostPolicyContentLengthRange(t *testing.T) {
	s := newTestStore("AKID", "SECRET", "demo-bucket", "cn-hangzhou")
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{
		MinBytes: 10,
		MaxBytes: 2048,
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
		if !ok || len(arr) != 3 {
			continue
		}
		if arr[0] != "content-length-range" {
			continue
		}
		found = true
		// json 数字反序列化为 float64
		if lo, _ := arr[1].(float64); int64(lo) != 10 {
			t.Fatalf("min = %v, want 10", arr[1])
		}
		if hi, _ := arr[2].(float64); int64(hi) != 2048 {
			t.Fatalf("max = %v, want 2048", arr[2])
		}
	}
	if !found {
		t.Fatalf("content-length-range not found in conditions: %v", doc.Conditions)
	}
}

// TestSignPostPolicyNoLimitOmitsRange 不设上限时不得写入 content-length-range。
func TestSignPostPolicyNoLimitOmitsRange(t *testing.T) {
	s := newTestStore("AKID", "SECRET", "demo-bucket", "cn-hangzhou")
	policy, err := s.SignPostPolicy(context.Background(), "k.txt", storage.PostPolicyOptions{})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}
	raw, _ := base64.StdEncoding.DecodeString(policy.Fields["policy"])
	if strings.Contains(string(raw), "content-length-range") {
		t.Fatalf("policy should not constrain size: %s", raw)
	}
}

// TestSignPostPolicyRequiresCredentials 缺凭证必须配置期失败，不能签出空签名。
func TestSignPostPolicyRequiresCredentials(t *testing.T) {
	s := newTestStore("", "", "demo-bucket", "cn-hangzhou")
	if _, err := s.SignPostPolicy(context.Background(), "k", storage.PostPolicyOptions{}); err == nil {
		t.Fatal("expected error when credentials are missing")
	}
}

// TestSignPostPolicyRejectsInvalidKey 键穿越不得进入签名。
func TestSignPostPolicyRejectsInvalidKey(t *testing.T) {
	s := newTestStore("AKID", "SECRET", "demo-bucket", "cn-hangzhou")
	if _, err := s.SignPostPolicy(context.Background(), "../escape", storage.PostPolicyOptions{}); err == nil {
		t.Fatal("expected ErrInvalidKey")
	}
}
