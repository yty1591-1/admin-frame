package domain

import (
	"fmt"
	"path"
	"strings"
	"unicode"
	"unicode/utf8"
)

// 内容策略：类别上限、扩展名白名单、MIME 映射、文件名消毒与魔数判定
// （docs/design/filestore/filestore.md §4.3 / §4.4）。
//
// 本文件是纯逻辑、无 IO：complete 阶段读到的文件头字节由调用方传入，
// 便于用固定样本做单测（TEST-02），也让 M4 接入扫描器时只需替换判定实现。

// MaxFilenameLength 与 file_object.filename 列宽一致。
const MaxFilenameLength = 255

// MaxExtensionLength 扩展名长度上限；超长基本是伪造（正常扩展名 ≤ 5）。
const MaxExtensionLength = 10

// CategoryPolicy 是单个类别的上传约束。
type CategoryPolicy struct {
	// MaxBytes 该类别单文件上限；与 filestore.max_file_bytes 取较小值生效。
	MaxBytes int64
	// Extensions 允许的扩展名（含点、小写、按字母序）。
	Extensions []string
}

// categoryPolicies 是类别约束的唯一真相（docs/design/filestore/filestore.md §4.4）。
//
// 与前端 frontend/packages/utils/src/helpers/upload.ts 的白名单刻意保持一致：
// 前端只做体验优化，服务端才是边界；两侧不一致会让用户「选了却被拒」。
var categoryPolicies = map[Category]CategoryPolicy{
	CategoryAvatar: {
		MaxBytes:   2 << 20,
		Extensions: []string{".jpeg", ".jpg", ".png", ".webp"},
	},
	CategoryAttachment: {
		MaxBytes: 32 << 20,
		Extensions: []string{
			".csv", ".doc", ".docx", ".gif", ".jpeg", ".jpg", ".pdf", ".png",
			".ppt", ".pptx", ".txt", ".webp", ".xls", ".xlsx", ".zip",
		},
	},
	CategoryContract: {
		MaxBytes:   64 << 20,
		Extensions: []string{".doc", ".docx", ".pdf"},
	},
	CategoryReceipt: {
		MaxBytes:   16 << 20,
		Extensions: []string{".jpeg", ".jpg", ".pdf", ".png"},
	},
	CategoryExport: {
		// 导出产物上限与全局硬上限对齐：导出是系统写侧，业务无理由更大。
		MaxBytes:   1 << 30,
		Extensions: []string{".csv", ".xlsx", ".zip"},
	},
}

// PolicyFor 返回类别约束；未知类别返回 ErrInvalidArgument。
func PolicyFor(category Category) (CategoryPolicy, error) {
	policy, ok := categoryPolicies[category]
	if !ok {
		return CategoryPolicy{}, fmt.Errorf("%w: unknown category %q", ErrInvalidArgument, category)
	}
	return policy, nil
}

// EffectiveMaxBytes 返回该类别的实际上限：min(类别上限, 全局硬上限)。
//
// 全局上限是运维可调的硬边界（含成本与网关约束），类别上限是业务口径；
// 取小值才能保证「调小全局上限」立即可生效，而不必同时改五个类别。
func EffectiveMaxBytes(category Category, maxFileBytes int64) (int64, error) {
	policy, err := PolicyFor(category)
	if err != nil {
		return 0, err
	}
	if maxFileBytes > 0 && maxFileBytes < policy.MaxBytes {
		return maxFileBytes, nil
	}
	return policy.MaxBytes, nil
}

// AllowedExtensions 返回类别允许的扩展名副本。
func AllowedExtensions(category Category) ([]string, error) {
	policy, err := PolicyFor(category)
	if err != nil {
		return nil, err
	}
	out := make([]string, len(policy.Extensions))
	copy(out, policy.Extensions)
	return out, nil
}

// Extension 返回文件名的扩展名（小写、含点）；无扩展名返回空串。
//
// 只用最后一段的点分：`report.tar.gz` 取 `.gz`，因为解压语义不属于本域，
// 而 `.gz` 不在任何类别白名单内会被拒绝——这比「取 .tar.gz」更安全。
func Extension(filename string) string {
	base := path.Base(strings.TrimSpace(filename))
	if base == "" || base == "." || base == "/" {
		return ""
	}
	ext := strings.ToLower(path.Ext(base))
	if len(ext) > MaxExtensionLength {
		return ""
	}
	return ext
}

// ValidateCategoryExtension 校验类别与扩展名组合（M1 的类型白名单，§4.3 第 2 条）。
//
// SVG 一律拒绝：它可携带脚本，在浏览器直接渲染即成为存储型 XSS。
// 前端 upload.ts 默认 allowSvg=false，服务端必须同样拒绝，不能依赖前端。
func ValidateCategoryExtension(category Category, ext string) error {
	if ext == ".svg" {
		return fmt.Errorf("%w: svg is never accepted (scriptable content)", ErrTypeRejected)
	}
	allowed, err := AllowedExtensions(category)
	if err != nil {
		return err
	}
	for _, candidate := range allowed {
		if candidate == ext {
			return nil
		}
	}
	return fmt.Errorf("%w: extension %q is not allowed for category %s",
		ErrTypeRejected, ext, category)
}

// contentTypeByExtension 是扩展名到 MIME 的映射。
//
// 服务端只信这张表，不采信客户端声明的 Content-Type：客户端可以声明
// image/png 却上传 HTML，浏览器按服务端返回的 Content-Type 渲染时就成了
// XSS 载体。未登记的扩展名返回空串，由调用方按 application/octet-stream 处理。
var contentTypeByExtension = map[string]string{
	".csv":  "text/csv",
	".doc":  "application/msword",
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".gif":  "image/gif",
	".jpeg": "image/jpeg",
	".jpg":  "image/jpeg",
	".pdf":  "application/pdf",
	".png":  "image/png",
	".ppt":  "application/vnd.ms-powerpoint",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".txt":  "text/plain; charset=utf-8",
	".webp": "image/webp",
	".xls":  "application/vnd.ms-excel",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".zip":  "application/zip",
}

// DefaultContentType 是未登记扩展名的兜底 MIME。
//
// 用 octet-stream 而不是 text/plain：后者会让浏览器直接内联渲染任意内容。
const DefaultContentType = "application/octet-stream"

// ContentTypeForExtension 返回扩展名对应的服务端 MIME。
func ContentTypeForExtension(ext string) string {
	if mime, ok := contentTypeByExtension[strings.ToLower(ext)]; ok {
		return mime
	}
	return DefaultContentType
}

// SanitizeFilename 消毒客户端文件名，仅供展示与下载头。
//
// 消毒规则（顺序执行，缺一不可）：
//  1. 去控制字符：换行会把 Content-Disposition 头拆成多行（响应头注入）；
//  2. 去路径段：`../../etc/passwd` 只保留 basename，避免前端把文件名当路径拼接；
//  3. 折叠连续空白、去首尾空白；
//  4. 空结果回退 `file`：空文件名会让 Content-Disposition 生成非法头；
//  5. 截断到列宽（按字符而非字节，避免切出半个 UTF-8 序列）。
func SanitizeFilename(raw string) string {
	cleaned := strings.Map(func(r rune) rune {
		if r == 0 || unicode.IsControl(r) {
			return -1
		}
		return r
	}, raw)
	cleaned = strings.ReplaceAll(cleaned, "\\", "/")
	cleaned = path.Base(cleaned)
	if isDotsOnly(cleaned) {
		cleaned = ""
	}
	cleaned = strings.Join(strings.Fields(cleaned), " ")
	if cleaned == "" {
		cleaned = "file"
	}
	return truncateRunes(cleaned, MaxFilenameLength)
}

// isDotsOnly 报告路径段是否只由点与斜杠构成（`.`、`..`、`/`）。
//
// 这类结果是路径穿越的残留：`path.Base("..")` 仍是 `..`，若原样保留，
// 下游把它拼进 URL 或键时会退回上一级目录。
func isDotsOnly(value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r != '.' && r != '/' {
			return false
		}
	}
	return true
}

// truncateRunes 按字符截断，保留扩展名（展示与 Content-Type 都依赖它）。
func truncateRunes(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	ext := path.Ext(value)
	extRunes := []rune(ext)
	// 扩展名本身就占满（或超长）时不保留，直接截断主体。
	if len(extRunes) >= limit {
		return string(runes[:limit])
	}
	keep := limit - len(extRunes)
	stem := runes[:keep]
	return string(stem) + ext
}

// ValidateDeclaredSize 校验声明大小：正数且不超过生效上限。
//
// 声明为 0 也拒绝：POST Policy 的 content-length-range 需要正的下界，
// 而 0 字节文件没有业务意义（空导出比无导出更误导）。
func ValidateDeclaredSize(category Category, size, maxFileBytes int64) error {
	if size <= 0 {
		return fmt.Errorf("%w: declared size must be positive", ErrSizeRejected)
	}
	limit, err := EffectiveMaxBytes(category, maxFileBytes)
	if err != nil {
		return err
	}
	if size > limit {
		return fmt.Errorf("%w: declared size %d exceeds the limit %d for category %s",
			ErrSizeRejected, size, limit, category)
	}
	return nil
}

// MagicPrefixes 是各扩展名允许的文件头前缀。
//
// M1 只做「明显不符」的拦截（如把可执行文件改名成 .png）；M4 接入
// ClamAV / 云审核做完整判定。这里刻意不追求完备：魔数只覆盖白名单内的
// 全部扩展名，避免「未登记即跳过」的静默放行。
var magicPrefixes = map[string][][]byte{
	".png":  {{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}},
	".jpg":  {{0xFF, 0xD8, 0xFF}},
	".jpeg": {{0xFF, 0xD8, 0xFF}},
	".gif":  {{'G', 'I', 'F', '8'}},
	".webp": {{'R', 'I', 'F', 'F'}},
	".pdf":  {{'%', 'P', 'D', 'F', '-'}},
	// docx / xlsx / pptx / zip 都是 ZIP 容器（本地文件头或空归档结尾）。
	".docx": {{'P', 'K', 0x03, 0x04}, {'P', 'K', 0x05, 0x06}},
	".xlsx": {{'P', 'K', 0x03, 0x04}, {'P', 'K', 0x05, 0x06}},
	".pptx": {{'P', 'K', 0x03, 0x04}, {'P', 'K', 0x05, 0x06}},
	".zip":  {{'P', 'K', 0x03, 0x04}, {'P', 'K', 0x05, 0x06}},
	// doc / xls / ppt 是 OLE 复合文档（CFB）。
	".doc": {{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}},
	".xls": {{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}},
	".ppt": {{0xD0, 0xCF, 0x11, 0xE0, 0xA1, 0xB1, 0x1A, 0xE1}},
	// csv / txt 是纯文本，无稳定魔数；按 UTF-8 合法性判定（见 looksLikeText）。
	".csv": {},
	".txt": {},
}

// MagicHeadBytes 是魔数判定需要读取的头部字节数（取最长前缀）。
const MagicHeadBytes = 8

// ValidateMagic 校验文件头与扩展名一致。
//
// head 不足 MagicHeadBytes 时按「样本过短」处理：上传 3 字节的 .png 必然是
// 伪造，但也可能是客户端流式上传的首包很小——因此只在 head 非空且不足时
// 判定前缀，绝不因样本短而放行。
func ValidateMagic(ext string, head []byte) error {
	prefixes, known := magicPrefixes[strings.ToLower(ext)]
	if !known {
		// 未登记魔数的扩展名（白名单内已全部登记）按不校验处理，
		// 但这条分支不应被白名单内的类别命中。
		return nil
	}
	if len(prefixes) == 0 {
		if looksLikeText(head) {
			return nil
		}
		return fmt.Errorf("%w: %q content is not valid UTF-8 text", ErrTypeRejected, ext)
	}
	for _, prefix := range prefixes {
		if hasPrefix(head, prefix) {
			return nil
		}
	}
	return fmt.Errorf("%w: file header does not match extension %q", ErrTypeRejected, ext)
}

// hasPrefix 报告 head 是否以 prefix 开头（head 可短于 prefix）。
func hasPrefix(head, prefix []byte) bool {
	if len(head) < len(prefix) {
		return false
	}
	for i := range prefix {
		if head[i] != prefix[i] {
			return false
		}
	}
	return true
}

// looksLikeText 粗略判定是否为 UTF-8 文本且不含 NUL。
//
// 只用于 csv / txt：它们没有魔数，唯一的「明显不是」是二进制内容
// （含 NUL 或非法 UTF-8 序列）。空 head 视为通过——真正的空文件会被
// 声明大小校验拦住，这里不必重复判定。
func looksLikeText(head []byte) bool {
	if len(head) == 0 {
		return true
	}
	for _, b := range head {
		if b == 0 {
			return false
		}
	}
	return validUTF8Prefix(head)
}

// validUTF8Prefix 判定字节串是否为合法 UTF-8 前缀（末尾可能截断多字节字符）。
//
// 截断是正常的：读取的是对象头部固定字节数，样本末尾正好切在
// 多字节字符中间不应判为「非文本」。因此先整体校验，再尝试剥掉
// 0～3 个高位尾部字节（多字节序列最长 4 字节）后复校。
func validUTF8Prefix(data []byte) bool {
	if utf8.Valid(data) {
		return true
	}
	for trim := 1; trim <= 3 && trim < len(data); trim++ {
		tail := data[len(data)-trim:]
		if !allHighBytes(tail) {
			continue
		}
		if utf8.Valid(data[:len(data)-trim]) {
			return true
		}
	}
	return false
}

// allHighBytes 报告字节串是否全为多字节序列的组成字节（>= 0x80）。
func allHighBytes(data []byte) bool {
	for _, b := range data {
		if b < 0x80 {
			return false
		}
	}
	return true
}
