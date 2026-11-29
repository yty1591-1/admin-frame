package storage_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

// fakeSigner 手动实现 PostPolicySigner / PartPresigner / PartLister / Copier，
// 用于验证 PrefixStore 的穿透探测与键改写（不依赖任何真实驱动）。
type fakeSigner struct {
	*storage.Memory
	lastKey string
}

func (f *fakeSigner) SignPostPolicy(_ context.Context, key string, _ storage.PostPolicyOptions) (storage.PostPolicy, error) {
	f.lastKey = key
	return storage.PostPolicy{
		URL:       "https://example.invalid/upload",
		Fields:    map[string]string{"key": key, "policy": "P"},
		FileField: "file",
	}, nil
}

func (f *fakeSigner) PresignUploadPart(_ context.Context, key, _ string, _ int32, _ time.Duration) (string, error) {
	f.lastKey = key
	return "https://example.invalid/part", nil
}

func (f *fakeSigner) ListParts(_ context.Context, key, _ string) ([]storage.UploadedPart, error) {
	f.lastKey = key
	return []storage.UploadedPart{{PartNumber: 1, Size: 5 << 20}}, nil
}

// TestPrefixStoreForwardsPostPolicy 包装层必须改写键前缀并保持能力探测一致。
func TestPrefixStoreForwardsPostPolicy(t *testing.T) {
	inner := &fakeSigner{Memory: storage.NewMemory(storage.MemoryConfig{})}
	t.Cleanup(func() { _ = inner.Close() })

	s, err := storage.WithPrefix(inner, "t-1")
	if err != nil {
		t.Fatal(err)
	}

	signer, ok := storage.AsPostPolicy(s)
	if !ok {
		t.Fatal("AsPostPolicy must unwrap PrefixStore when inner supports it")
	}
	policy, err := signer.SignPostPolicy(context.Background(), "a.pdf", storage.PostPolicyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// 内层应收到带前缀的完整键
	if inner.lastKey != "t-1/a.pdf" {
		t.Fatalf("inner key = %q, want t-1/a.pdf", inner.lastKey)
	}
	// 表单里的 key 必须是完整键（签名对象），不能被 strip 成相对路径
	if policy.Fields["key"] != "t-1/a.pdf" {
		t.Fatalf("policy key = %q, want t-1/a.pdf", policy.Fields["key"])
	}
}

// TestPrefixStoreForwardsPartInterfaces 分片直传签名与列举同样要穿透。
func TestPrefixStoreForwardsPartInterfaces(t *testing.T) {
	inner := &fakeSigner{Memory: storage.NewMemory(storage.MemoryConfig{})}
	t.Cleanup(func() { _ = inner.Close() })

	s, err := storage.WithPrefix(inner, "t-2")
	if err != nil {
		t.Fatal(err)
	}

	pp, ok := storage.AsPartPresigner(s)
	if !ok {
		t.Fatal("AsPartPresigner must unwrap PrefixStore")
	}
	if _, err := pp.PresignUploadPart(context.Background(), "b.bin", "uid", 1, 0); err != nil {
		t.Fatal(err)
	}
	if inner.lastKey != "t-2/b.bin" {
		t.Fatalf("presign key = %q", inner.lastKey)
	}

	pl, ok := storage.AsPartLister(s)
	if !ok {
		t.Fatal("AsPartLister must unwrap PrefixStore")
	}
	parts, err := pl.ListParts(context.Background(), "b.bin", "uid")
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 1 || parts[0].PartNumber != 1 {
		t.Fatalf("parts = %+v", parts)
	}
	if inner.lastKey != "t-2/b.bin" {
		t.Fatalf("list parts key = %q", inner.lastKey)
	}
}

// TestPrefixStoreCopyRewritesBothKeys Copy 的源与目标都必须加前缀。
func TestPrefixStoreCopyRewritesBothKeys(t *testing.T) {
	ctx := context.Background()
	inner := storage.NewMemory(storage.MemoryConfig{})
	t.Cleanup(func() { _ = inner.Close() })

	s, err := storage.WithPrefix(inner, "t-3")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Put(ctx, "src.txt", strings.NewReader("x"), storage.PutOptions{}); err != nil {
		t.Fatal(err)
	}

	copier, ok := storage.AsCopier(s)
	if !ok {
		t.Fatal("AsCopier must unwrap PrefixStore (memory implements Copier)")
	}
	info, err := copier.Copy(ctx, "src.txt", "dst.txt", storage.CopyOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if info.Key != "dst.txt" {
		t.Fatalf("info.Key = %q, want relative key", info.Key)
	}
	// 未加前缀的键不得出现
	if ok, _ := inner.Exists(ctx, "dst.txt"); ok {
		t.Fatal("copy must not write outside the prefix")
	}
	if ok, _ := inner.Exists(ctx, "t-3/dst.txt"); !ok {
		t.Fatal("copy must write under the prefix")
	}
}

// TestPrefixStoreSignPostPolicyKeyMismatch 内层返回的 key 与前缀不一致时必须报错，
// 否则调用方会拿到一个指向错误对象的表单。
func TestPrefixStoreSignPostPolicyKeyMismatch(t *testing.T) {
	inner := &badSigner{Memory: storage.NewMemory(storage.MemoryConfig{})}
	t.Cleanup(func() { _ = inner.Close() })

	s, err := storage.WithPrefix(inner, "t-4")
	if err != nil {
		t.Fatal(err)
	}
	signer, ok := storage.AsPostPolicy(s)
	if !ok {
		t.Fatal("expected PostPolicy support")
	}
	if _, err := signer.SignPostPolicy(context.Background(), "a.pdf", storage.PostPolicyOptions{}); !errors.Is(err, storage.ErrInvalidConfig) {
		t.Fatalf("err = %v, want ErrInvalidConfig", err)
	}
}

// badSigner 故意返回与请求键不符的 key，用于验证包装层的防呆校验。
type badSigner struct {
	*storage.Memory
}

func (b *badSigner) SignPostPolicy(_ context.Context, key string, _ storage.PostPolicyOptions) (storage.PostPolicy, error) {
	return storage.PostPolicy{
		URL:       "https://example.invalid/upload",
		Fields:    map[string]string{"key": key + "-WRONG", "policy": "P"},
		FileField: "file",
	}, nil
}
