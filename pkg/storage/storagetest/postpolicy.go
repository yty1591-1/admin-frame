package storagetest

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

// PostPolicyContract 验证 PostPolicySigner 的契约（POLICY-01～03）。
//
// 调用方负责提供能真实签名的 Store（云驱动）。不支持该能力的 Store 应
// 用 PostPolicyUnsupported 断言，而不是调用本函数。
func PostPolicyContract(t *testing.T, store storage.Store) {
	t.Helper()
	signer, ok := storage.AsPostPolicy(store)
	if !ok {
		t.Fatalf("store %T does not implement PostPolicySigner", store)
	}
	ctx := context.Background()

	// POLICY-02：字段完整性与 content-length-range 内容。
	policy, err := signer.SignPostPolicy(ctx, "policy/hello.txt", storage.PostPolicyOptions{
		ContentType: "text/plain",
		MinBytes:    1,
		MaxBytes:    1 << 20,
		Expiry:      10 * time.Minute,
	})
	if err != nil {
		t.Fatalf("SignPostPolicy: %v", err)
	}
	if policy.URL == "" {
		t.Fatal("policy URL is empty")
	}
	if policy.FileField == "" {
		t.Fatal("policy FileField is empty")
	}
	for _, required := range []string{"key", "policy"} {
		if policy.Fields[required] == "" {
			t.Fatalf("policy fields missing %q: %v", required, policy.Fields)
		}
	}
	if got := policy.Fields["key"]; got != "policy/hello.txt" {
		t.Fatalf("policy key = %q", got)
	}
	if policy.ExpiresAt.IsZero() {
		t.Fatal("policy ExpiresAt is zero")
	}

	// POLICY-03：过期时间必须落在请求的 TTL 附近，不能是零值或远期。
	if d := time.Until(policy.ExpiresAt); d <= 0 || d > 11*time.Minute {
		t.Fatalf("policy ExpiresAt out of range: in %v", d)
	}

	// MaxBytes <= 0 表示不设上限；不应因此报错，但也不应产生空表单。
	noLimit, err := signer.SignPostPolicy(ctx, "policy/nolimit.txt", storage.PostPolicyOptions{
		Expiry: time.Minute,
	})
	if err != nil {
		t.Fatalf("SignPostPolicy without limit: %v", err)
	}
	if noLimit.Fields["policy"] == "" {
		t.Fatal("policy without limit must still carry policy field")
	}
}

// PostPolicyUnsupported 断言 Store 明确不支持 POST Policy（POLICY-01）。
//
// memory / local 必须走这条路径：它们既没有签名能力，也没有可直传的端点。
// 判断依据只能是 AsPostPolicy：它已对 PrefixStore 做了内层穿透探测。
func PostPolicyUnsupported(t *testing.T, store storage.Store) {
	t.Helper()
	if _, ok := storage.AsPostPolicy(store); ok {
		t.Fatalf("store %T must not advertise PostPolicySigner", store)
	}
}

// DelimiterContract 验证 ListOptions.Delimiter 的目录折叠语义。
//
// 调用方需提供空 Store（或可隔离前缀的 Store，此时键用相对路径）。
func DelimiterContract(t *testing.T, store storage.Store) {
	t.Helper()
	ctx := context.Background()
	base := "delim"
	keys := []string{
		base + "/root.txt",
		base + "/a/one.txt",
		base + "/a/two.txt",
		base + "/b/three.txt",
	}
	for _, k := range keys {
		if _, err := store.Put(ctx, k, bytes.NewReader([]byte(k)), storage.PutOptions{}); err != nil {
			t.Fatalf("Put %s: %v", k, err)
		}
	}
	t.Cleanup(func() {
		for _, k := range keys {
			_ = store.Delete(context.Background(), k)
		}
	})

	res, err := store.List(ctx, storage.ListOptions{
		Prefix:    base + "/",
		Delimiter: "/",
		Limit:     100,
	})
	if err != nil {
		t.Fatalf("List: %v", err)
	}

	// 同层对象只有 root.txt；a/ 与 b/ 折叠为公共前缀。
	var gotObjects []string
	for _, it := range res.Items {
		gotObjects = append(gotObjects, it.Key)
	}
	if len(gotObjects) != 1 || gotObjects[0] != base+"/root.txt" {
		t.Fatalf("objects = %v, want [%s/root.txt]", gotObjects, base)
	}

	wantPrefixes := map[string]bool{base + "/a/": true, base + "/b/": true}
	if len(res.CommonPrefixes) != len(wantPrefixes) {
		t.Fatalf("common prefixes = %v, want %v", res.CommonPrefixes, wantPrefixes)
	}
	for _, p := range res.CommonPrefixes {
		if !wantPrefixes[p] {
			t.Fatalf("unexpected common prefix %q (all: %v)", p, res.CommonPrefixes)
		}
	}

	// 不带 Delimiter 时，四个对象都必须可见。
	flat, err := store.List(ctx, storage.ListOptions{Prefix: base + "/", Limit: 100})
	if err != nil {
		t.Fatalf("List without delimiter: %v", err)
	}
	if len(flat.Items) != len(keys) {
		t.Fatalf("flat list has %d items, want %d", len(flat.Items), len(keys))
	}
	if len(flat.CommonPrefixes) != 0 {
		t.Fatalf("flat list must not return common prefixes, got %v", flat.CommonPrefixes)
	}
}

// CopyContract 验证 Copier 的语义（存在性、元数据继承与替换）。
func CopyContract(t *testing.T, store storage.Store) {
	t.Helper()
	copier, ok := storage.AsCopier(store)
	if !ok {
		t.Fatalf("store %T does not implement Copier", store)
	}
	ctx := context.Background()
	src := "copy/src.txt"
	dst := "copy/dst.txt"
	t.Cleanup(func() {
		_ = store.Delete(context.Background(), src)
		_ = store.Delete(context.Background(), dst)
	})

	payload := []byte("copy-me")
	if _, err := store.Put(ctx, src, bytes.NewReader(payload), storage.PutOptions{
		ContentType: "text/plain",
		Metadata:    map[string]string{"origin": "src"},
	}); err != nil {
		t.Fatalf("Put: %v", err)
	}

	info, err := copier.Copy(ctx, src, dst, storage.CopyOptions{})
	if err != nil {
		t.Fatalf("Copy: %v", err)
	}
	if info.Key != dst {
		t.Fatalf("copy info.Key = %q", info.Key)
	}
	if info.Size != int64(len(payload)) {
		t.Fatalf("copy size = %d, want %d", info.Size, len(payload))
	}
	if info.ContentType != "text/plain" {
		t.Fatalf("copy content type = %q", info.ContentType)
	}

	rc, _, err := store.Get(ctx, dst)
	if err != nil {
		t.Fatalf("Get copied: %v", err)
	}
	body, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil {
		t.Fatalf("read copied: %v", err)
	}
	if !bytes.Equal(body, payload) {
		t.Fatalf("copied body = %q", body)
	}

	// Replace 时元数据必须整体替换，不能残留源对象的值。
	if _, err := copier.Copy(ctx, src, dst, storage.CopyOptions{
		Replace:  true,
		Metadata: map[string]string{"origin": "replaced"},
	}); err != nil {
		t.Fatalf("Copy with replace: %v", err)
	}
	st, err := store.Stat(ctx, dst)
	if err != nil {
		t.Fatalf("Stat replaced: %v", err)
	}
	if st.Metadata["origin"] != "replaced" {
		t.Fatalf("replaced metadata = %v", st.Metadata)
	}

	// 源不存在必须返回 ErrNotFound，不能静默成功。
	if _, err := copier.Copy(ctx, "copy/missing.txt", "copy/x.txt", storage.CopyOptions{}); !errors.Is(err, storage.ErrNotFound) {
		t.Fatalf("copy missing err = %v, want ErrNotFound", err)
	}
}

// PartListerUnsupported 断言 Store 不支持分片直传相关能力。
//
// 同样只依据 As* 探测函数，它们已处理 PrefixStore 的内层穿透。
func PartListerUnsupported(t *testing.T, store storage.Store) {
	t.Helper()
	if _, ok := storage.AsPartPresigner(store); ok {
		t.Fatalf("store %T must not advertise PartPresigner", store)
	}
	if _, ok := storage.AsPartLister(store); ok {
		t.Fatalf("store %T must not advertise PartLister", store)
	}
}
