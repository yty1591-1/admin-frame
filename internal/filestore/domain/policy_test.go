package domain_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// TestCategoryPoliciesMatchDocument 守护 §4.4 的类别上限与扩展名白名单。
func TestCategoryPoliciesMatchDocument(t *testing.T) {
	want := map[domain.Category][]string{
		domain.CategoryAvatar:     {".jpeg", ".jpg", ".png", ".webp"},
		domain.CategoryAttachment: {".csv", ".doc", ".docx", ".gif", ".jpeg", ".jpg", ".pdf", ".png", ".ppt", ".pptx", ".txt", ".webp", ".xls", ".xlsx", ".zip"},
		domain.CategoryContract:   {".doc", ".docx", ".pdf"},
		domain.CategoryReceipt:    {".jpeg", ".jpg", ".pdf", ".png"},
		domain.CategoryExport:     {".csv", ".xlsx", ".zip"},
	}
	if len(want) != len(domain.Categories()) {
		t.Fatalf("policy table covers %d categories, domain declares %d",
			len(want), len(domain.Categories()))
	}
	for category, extensions := range want {
		got, err := domain.AllowedExtensions(category)
		if err != nil {
			t.Fatalf("AllowedExtensions(%s): %v", category, err)
		}
		if strings.Join(got, ",") != strings.Join(extensions, ",") {
			t.Fatalf("%s extensions = %v, want %v", category, got, extensions)
		}
		// 返回副本：调用方改动不得污染全局策略。
		got[0] = ".exe"
		again, err := domain.AllowedExtensions(category)
		if err != nil {
			t.Fatalf("AllowedExtensions(%s): %v", category, err)
		}
		if again[0] != extensions[0] {
			t.Fatalf("%s extensions must be a copy", category)
		}
	}
}

// TestPolicyForRejectsUnknownCategory 未知类别 fail closed。
func TestPolicyForRejectsUnknownCategory(t *testing.T) {
	if _, err := domain.PolicyFor(domain.Category("video")); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("unknown category must be rejected, got %v", err)
	}
	if _, err := domain.AllowedExtensions(domain.Category("video")); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("unknown category must be rejected, got %v", err)
	}
	if _, err := domain.EffectiveMaxBytes(domain.Category("video"), 0); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("unknown category must be rejected, got %v", err)
	}
}

// TestEffectiveMaxBytesTakesSmaller 全局上限调小必须立即生效。
func TestEffectiveMaxBytesTakesSmaller(t *testing.T) {
	cases := []struct {
		category domain.Category
		global   int64
		want     int64
	}{
		{domain.CategoryAvatar, 0, 2 << 20},            // 0 = 不设全局上限
		{domain.CategoryAvatar, 1 << 20, 1 << 20},      // 全局更小
		{domain.CategoryContract, 128 << 20, 64 << 20}, // 类别更小
		{domain.CategoryExport, 0, 1 << 30},
	}
	for _, tc := range cases {
		got, err := domain.EffectiveMaxBytes(tc.category, tc.global)
		if err != nil {
			t.Fatalf("EffectiveMaxBytes(%s, %d): %v", tc.category, tc.global, err)
		}
		if got != tc.want {
			t.Fatalf("EffectiveMaxBytes(%s, %d) = %d, want %d", tc.category, tc.global, got, tc.want)
		}
	}
}

// TestExtensionExtraction 扩展名取最后一段并转小写。
func TestExtensionExtraction(t *testing.T) {
	cases := map[string]string{
		"报告.PDF":          ".pdf",
		"头像.png":          ".png",
		"../../etc/x.PNG": ".png",
		"report.tar.gz":   ".gz",
		"no extension":    "",
		"trailing.":       ".",
		"":                "",
		"   ":             "",
		string([]byte{'.', 'a'}) + strings.Repeat("b", 20): "", // 超长扩展名丢弃
	}
	for name, want := range cases {
		if got := domain.Extension(name); got != want {
			t.Fatalf("Extension(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestValidateCategoryExtensionRejectsSVGAlway SVG 必须无条件拒绝（存储型 XSS）。
func TestValidateCategoryExtensionRejectsSVGAlway(t *testing.T) {
	for _, category := range domain.Categories() {
		err := domain.ValidateCategoryExtension(category, ".svg")
		if !errors.Is(err, domain.ErrTypeRejected) {
			t.Fatalf("%s must reject svg, got %v", category, err)
		}
	}
}

// TestValidateCategoryExtensionWhitelist 白名单外扩展名一律拒绝。
func TestValidateCategoryExtensionWhitelist(t *testing.T) {
	if err := domain.ValidateCategoryExtension(domain.CategoryAvatar, ".png"); err != nil {
		t.Fatalf("avatar/png must pass: %v", err)
	}
	// 头像不允许文档：类别隔离是为了避免头像位被塞进可下载文档。
	if err := domain.ValidateCategoryExtension(domain.CategoryAvatar, ".pdf"); !errors.Is(err, domain.ErrTypeRejected) {
		t.Fatalf("avatar/pdf must be rejected, got %v", err)
	}
	if err := domain.ValidateCategoryExtension(domain.CategoryAvatar, ".exe"); !errors.Is(err, domain.ErrTypeRejected) {
		t.Fatalf("avatar/exe must be rejected, got %v", err)
	}
	if err := domain.ValidateCategoryExtension(domain.Category("video"), ".png"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("unknown category must surface ErrInvalidArgument, got %v", err)
	}
}

// TestContentTypeForExtension 服务端 MIME 表覆盖白名单且兜底为 octet-stream。
func TestContentTypeForExtension(t *testing.T) {
	if got := domain.ContentTypeForExtension(".PDF"); got != "application/pdf" {
		t.Fatalf("pdf content type = %q", got)
	}
	if got := domain.ContentTypeForExtension(".txt"); !strings.HasPrefix(got, "text/plain") {
		t.Fatalf("txt content type = %q", got)
	}
	if got := domain.ContentTypeForExtension(".unknown"); got != domain.DefaultContentType {
		t.Fatalf("unknown content type = %q", got)
	}
	// 白名单内每个扩展名都必须有 MIME 映射，否则浏览器会按 octet-stream
	// 下载本可内联展示的图片。
	for _, category := range domain.Categories() {
		extensions, err := domain.AllowedExtensions(category)
		if err != nil {
			t.Fatalf("extensions: %v", err)
		}
		for _, ext := range extensions {
			if domain.ContentTypeForExtension(ext) == domain.DefaultContentType {
				t.Fatalf("%s/%s has no MIME mapping", category, ext)
			}
		}
	}
}

// TestSanitizeFilenameStripsInjection 文件名消毒必须挡住响应头注入与路径穿越。
func TestSanitizeFilenameStripsInjection(t *testing.T) {
	cases := map[string]string{
		"../../etc/passwd":      "passwd",
		`C:\Users\x\报告.pdf`:     "报告.pdf",
		"报告\r\nX-Injected: 1":   "报告X-Injected: 1",
		"  spaced   out .png  ": "spaced out .png",
		"":                      "file",
		"..":                    "file",
		"/":                     "file",
		"a\x00b\x01c.txt":       "abc.txt",
	}
	for raw, want := range cases {
		if got := domain.SanitizeFilename(raw); got != want {
			t.Fatalf("SanitizeFilename(%q) = %q, want %q", raw, got, want)
		}
	}
}

// TestSanitizeFilenameTruncatesRunes 截断按字符而非字节，且保留扩展名。
func TestSanitizeFilenameTruncatesRunes(t *testing.T) {
	long := strings.Repeat("中", domain.MaxFilenameLength) + ".pdf"
	got := domain.SanitizeFilename(long)
	if len([]rune(got)) != domain.MaxFilenameLength {
		t.Fatalf("rune length = %d, want %d", len([]rune(got)), domain.MaxFilenameLength)
	}
	if !strings.HasSuffix(got, ".pdf") {
		t.Fatalf("extension must be preserved, got %q", got[:8])
	}
	// 没有扩展名的超长文件名也要截断到列宽。
	plain := domain.SanitizeFilename(strings.Repeat("a", domain.MaxFilenameLength+10))
	if len(plain) != domain.MaxFilenameLength {
		t.Fatalf("plain length = %d", len(plain))
	}
}

// TestValidateDeclaredSize 声明大小校验：正数且不超生效上限。
func TestValidateDeclaredSize(t *testing.T) {
	if err := domain.ValidateDeclaredSize(domain.CategoryAvatar, 1024, 0); err != nil {
		t.Fatalf("valid size: %v", err)
	}
	if err := domain.ValidateDeclaredSize(domain.CategoryAvatar, 0, 0); !errors.Is(err, domain.ErrSizeRejected) {
		t.Fatalf("zero size must be rejected, got %v", err)
	}
	if err := domain.ValidateDeclaredSize(domain.CategoryAvatar, -1, 0); !errors.Is(err, domain.ErrSizeRejected) {
		t.Fatalf("negative size must be rejected, got %v", err)
	}
	if err := domain.ValidateDeclaredSize(domain.CategoryAvatar, 3<<20, 0); !errors.Is(err, domain.ErrSizeRejected) {
		t.Fatalf("over category limit must be rejected, got %v", err)
	}
	if err := domain.ValidateDeclaredSize(domain.CategoryAvatar, 2<<20, 0); err != nil {
		t.Fatalf("exactly at limit must pass: %v", err)
	}
	if err := domain.ValidateDeclaredSize(domain.CategoryContract, 2<<20, 1<<20); !errors.Is(err, domain.ErrSizeRejected) {
		t.Fatalf("over global limit must be rejected, got %v", err)
	}
	if err := domain.ValidateDeclaredSize(domain.Category("video"), 1, 0); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("unknown category must surface ErrInvalidArgument, got %v", err)
	}
}

// TestValidateMagicRecognisesWhitelistedFormats 覆盖白名单内全部魔数。
func TestValidateMagicRecognisesWhitelistedFormats(t *testing.T) {
	cases := map[string][]byte{
		".png":  {0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A},
		".jpg":  {0xFF, 0xD8, 0xFF, 0xE0},
		".jpeg": {0xFF, 0xD8, 0xFF, 0xE1},
		".gif":  {'G', 'I', 'F', '8', '9', 'a'},
		".webp": {'R', 'I', 'F', 'F', 0, 0, 0, 0},
		".pdf":  {'%', 'P', 'D', 'F', '-', '1', '.', '7'},
		".docx": {'P', 'K', 0x03, 0x04, 0, 0, 0, 0},
		".xlsx": {'P', 'K', 0x03, 0x04, 0, 0, 0, 0},
		".pptx": {'P', 'K', 0x05, 0x06, 0, 0, 0, 0},
		".zip":  {'P', 'K', 0x03, 0x04, 0, 0, 0, 0},
		".doc":  {0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1},
		".xls":  {0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1},
		".ppt":  {0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1},
	}
	for ext, head := range cases {
		if err := domain.ValidateMagic(ext, head); err != nil {
			t.Fatalf("ValidateMagic(%s) = %v", ext, err)
		}
		// 大小写不敏感：扩展名来源可能是用户文件名，虽已在入口小写化。
		if err := domain.ValidateMagic(strings.ToUpper(ext), head); err != nil {
			t.Fatalf("ValidateMagic(%s uppercase) = %v", ext, err)
		}
	}
}

// TestValidateMagicRejectsMismatch 扩展名与内容不符必须拒绝。
func TestValidateMagicRejectsMismatch(t *testing.T) {
	// PE 头改成 .png 上传。
	exe := []byte{'M', 'Z', 0x90, 0x00, 0x03, 0x00, 0x00, 0x00}
	if err := domain.ValidateMagic(".png", exe); !errors.Is(err, domain.ErrTypeRejected) {
		t.Fatalf("exe masquerading as png must be rejected, got %v", err)
	}
	// PNG 头改成 .pdf 上传。
	png := []byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}
	if err := domain.ValidateMagic(".pdf", png); !errors.Is(err, domain.ErrTypeRejected) {
		t.Fatalf("png masquerading as pdf must be rejected, got %v", err)
	}
}

// TestValidateMagicTextFormats csv/txt 按 UTF-8 文本判定。
func TestValidateMagicTextFormats(t *testing.T) {
	if err := domain.ValidateMagic(".csv", []byte("a,b,c\n1,2,3\n")); err != nil {
		t.Fatalf("utf8 csv must pass: %v", err)
	}
	if err := domain.ValidateMagic(".txt", nil); err != nil {
		t.Fatalf("empty head must pass: %v", err)
	}
	if err := domain.ValidateMagic(".txt", []byte{'a', 0x00, 'b'}); !errors.Is(err, domain.ErrTypeRejected) {
		t.Fatalf("NUL bytes must be rejected, got %v", err)
	}
	if err := domain.ValidateMagic(".csv", []byte{0xFF, 0xFE, 0x00, 0x01}); !errors.Is(err, domain.ErrTypeRejected) {
		t.Fatalf("binary content must be rejected, got %v", err)
	}
	// 截断在多字节字符中间的样本仍是合法前缀。
	full := []byte("报告")
	if err := domain.ValidateMagic(".txt", full[:len(full)-1]); err != nil {
		t.Fatalf("truncated rune prefix must pass: %v", err)
	}
}

// TestValidateMagicUnknownExtensionPasses 未登记扩展名不校验（白名单已挡住）。
func TestValidateMagicUnknownExtensionPasses(t *testing.T) {
	if err := domain.ValidateMagic(".exe", []byte{'M', 'Z'}); err != nil {
		t.Fatalf("unregistered extension is validated elsewhere: %v", err)
	}
}
