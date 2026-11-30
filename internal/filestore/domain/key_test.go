package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// TestBuildObjectKeyFollowsSpec 键格式必须是 {category}/{tenant}/{yyyy}/{mm}/{fileID}.{ext}。
func TestBuildObjectKeyFollowsSpec(t *testing.T) {
	key, err := domain.BuildObjectKey(domain.KeyParts{
		Category:  domain.CategoryContract,
		TenantID:  "t_01HQ",
		FileID:    "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		Extension: ".PDF",
		YearMonth: "2026/11",
	})
	if err != nil {
		t.Fatalf("BuildObjectKey: %v", err)
	}
	want := "contract/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.pdf"
	if key != want {
		t.Fatalf("key = %q, want %q", key, want)
	}
}

// TestBuildObjectKeyNormalisesExtension 扩展名可省略前导点。
func TestBuildObjectKeyNormalisesExtension(t *testing.T) {
	key, err := domain.BuildObjectKey(domain.KeyParts{
		Category:  domain.CategoryAvatar,
		TenantID:  "t_01HQ",
		FileID:    "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		Extension: "png",
		YearMonth: "2026/11",
	})
	if err != nil {
		t.Fatalf("BuildObjectKey: %v", err)
	}
	if !strings.HasSuffix(key, ".png") {
		t.Fatalf("extension must be dot-prefixed, got %q", key)
	}
	// 无扩展名合法。
	key, err = domain.BuildObjectKey(domain.KeyParts{
		Category:  domain.CategoryAvatar,
		TenantID:  "t_01HQ",
		FileID:    "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		YearMonth: "2026/11",
	})
	if err != nil {
		t.Fatalf("BuildObjectKey without extension: %v", err)
	}
	if strings.Contains(key[len("avatar/t_01HQ/2026/11/"):], ".") {
		t.Fatalf("key must not gain an extension, got %q", key)
	}
}

// TestBuildObjectKeyRejectsBadParts 每一段都必须由服务端保证，非法即拒绝。
func TestBuildObjectKeyRejectsBadParts(t *testing.T) {
	base := domain.KeyParts{
		Category:  domain.CategoryAvatar,
		TenantID:  "t_01HQ",
		FileID:    "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		Extension: ".png",
		YearMonth: "2026/11",
	}
	cases := map[string]func(*domain.KeyParts){
		"unknown category":    func(p *domain.KeyParts) { p.Category = domain.Category("video") },
		"empty tenant":        func(p *domain.KeyParts) { p.TenantID = "  " },
		"empty file id":       func(p *domain.KeyParts) { p.FileID = "" },
		"bad year month":      func(p *domain.KeyParts) { p.YearMonth = "2026-11" },
		"short year month":    func(p *domain.KeyParts) { p.YearMonth = "26/11" },
		"too long ext":        func(p *domain.KeyParts) { p.Extension = "." + strings.Repeat("x", 20) },
		"traversal in file":   func(p *domain.KeyParts) { p.FileID = "../etc" },
		"traversal in tenant": func(p *domain.KeyParts) { p.TenantID = "t/../../x" },
	}
	for name, mutate := range cases {
		parts := base
		mutate(&parts)
		if _, err := domain.BuildObjectKey(parts); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Fatalf("%s must be rejected, got %v", name, err)
		}
	}
}

// TestKeyPrefixScopesToTenant 前缀必须绑定租户，防跨租户列举。
func TestKeyPrefixScopesToTenant(t *testing.T) {
	prefix, err := domain.KeyPrefix(domain.CategoryReceipt, " t_01HQ ")
	if err != nil {
		t.Fatalf("KeyPrefix: %v", err)
	}
	if prefix != "receipt/t_01HQ/" {
		t.Fatalf("prefix = %q", prefix)
	}
	if _, err := domain.KeyPrefix(domain.Category("video"), "t_01HQ"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("unknown category must be rejected, got %v", err)
	}
	if _, err := domain.KeyPrefix(domain.CategoryReceipt, "   "); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("empty tenant must be rejected, got %v", err)
	}
}

// TestValidateObjectKeyBindsKeyToTenant 键与元数据不一致必须拒绝（纵深防御）。
func TestValidateObjectKeyBindsKeyToTenant(t *testing.T) {
	key := "receipt/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.pdf"
	if err := domain.ValidateObjectKey(key, domain.CategoryReceipt, "t_01HQ"); err != nil {
		t.Fatalf("valid key: %v", err)
	}
	// 类别不一致。
	if err := domain.ValidateObjectKey(key, domain.CategoryContract, "t_01HQ"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("category mismatch must be rejected, got %v", err)
	}
	// 租户不一致：这是篡改数据的痕迹。
	if err := domain.ValidateObjectKey(key, domain.CategoryReceipt, "t_other"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("tenant mismatch must be rejected, got %v", err)
	}
	// 结构性非法键。
	if err := domain.ValidateObjectKey("receipt//2026/11/x.pdf", domain.CategoryReceipt, "t_01HQ"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("malformed key must be rejected, got %v", err)
	}
	if err := domain.ValidateObjectKey("../../etc/passwd", domain.CategoryReceipt, "t_01HQ"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("traversal key must be rejected, got %v", err)
	}
}
