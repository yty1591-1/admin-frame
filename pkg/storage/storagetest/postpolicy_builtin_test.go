package storagetest_test

import (
	"testing"

	"github.com/admin-frame/admin-frame/pkg/storage"
	"github.com/admin-frame/admin-frame/pkg/storage/storagetest"
)

// TestPostPolicyUnsupportedMemory 对应 POLICY-01：内存后端必须明确拒绝。
func TestPostPolicyUnsupportedMemory(t *testing.T) {
	s := storage.NewMemory(storage.MemoryConfig{})
	t.Cleanup(func() { _ = s.Close() })
	storagetest.PostPolicyUnsupported(t, s)
	storagetest.PartListerUnsupported(t, s)
}

// TestPostPolicyUnsupportedLocal 对应 POLICY-01：本地后端必须明确拒绝。
func TestPostPolicyUnsupportedLocal(t *testing.T) {
	s, err := storage.OpenLocal(storage.LocalConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	storagetest.PostPolicyUnsupported(t, s)
	storagetest.PartListerUnsupported(t, s)
}

// TestPostPolicyUnsupportedPrefixedMemory 包装层不得「假装支持」。
func TestPostPolicyUnsupportedPrefixedMemory(t *testing.T) {
	inner := storage.NewMemory(storage.MemoryConfig{})
	t.Cleanup(func() { _ = inner.Close() })
	s, err := storage.WithPrefix(inner, "tenant-y")
	if err != nil {
		t.Fatal(err)
	}
	storagetest.PostPolicyUnsupported(t, s)
}

func TestDelimiterMemory(t *testing.T) {
	s := storage.NewMemory(storage.MemoryConfig{})
	t.Cleanup(func() { _ = s.Close() })
	storagetest.DelimiterContract(t, s)
}

func TestDelimiterLocal(t *testing.T) {
	s, err := storage.OpenLocal(storage.LocalConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	storagetest.DelimiterContract(t, s)
}

func TestCopyMemory(t *testing.T) {
	s := storage.NewMemory(storage.MemoryConfig{})
	t.Cleanup(func() { _ = s.Close() })
	storagetest.CopyContract(t, s)
}

func TestCopyLocal(t *testing.T) {
	s, err := storage.OpenLocal(storage.LocalConfig{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	storagetest.CopyContract(t, s)
}
