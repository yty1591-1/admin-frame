package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

const (
	// MaxFlatDocumentBytes 是安装导入等内存解析的上限，防止过大载荷。
	MaxFlatDocumentBytes = 256 << 10
)

// FlatDocument 把内存中的 YAML / JSON 文档展平为「点分路径 → 字符串」。
//
// 与 FlatValues 不同：不解析 include、不访问文件系统，适合安装向导上传的配置体。
// 格式自动识别：首个非空白字节为 '{' 或 '[' 时按 JSON，否则按 YAML。
func FlatDocument(data []byte) (map[string]string, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, fmt.Errorf("config: document is empty")
	}
	if len(data) > MaxFlatDocumentBytes {
		return nil, fmt.Errorf("config: document exceeds %d bytes", MaxFlatDocumentBytes)
	}
	var root any
	switch trimmed[0] {
	case '{', '[':
		if err := json.Unmarshal(trimmed, &root); err != nil {
			return nil, fmt.Errorf("config: invalid json: %w", err)
		}
	default:
		decoder := yaml.NewDecoder(bytes.NewReader(trimmed))
		if err := decoder.Decode(&root); err != nil {
			return nil, fmt.Errorf("config: invalid yaml: %w", err)
		}
		var extra any
		if err := decoder.Decode(&extra); err == nil {
			return nil, fmt.Errorf("config: multiple YAML documents are not supported")
		}
	}
	normalized, err := normalizeDocumentTree(root)
	if err != nil {
		return nil, err
	}
	asMap, ok := normalized.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("config: document root must be an object")
	}
	if _, hasInclude := asMap[includeKey]; hasInclude {
		return nil, fmt.Errorf("config: include is not allowed in uploaded documents")
	}
	flat := make(map[string]string)
	flattenNode("", asMap, flat)
	return flat, nil
}

// normalizeDocumentTree 把 YAML 可能产出的 map[any]any 递归规范成 map[string]any。
func normalizeDocumentTree(value any) (any, error) {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			normalized, err := normalizeDocumentTree(child)
			if err != nil {
				return nil, err
			}
			out[key] = normalized
		}
		return out, nil
	case map[any]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			text, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("config: map keys must be strings")
			}
			normalized, err := normalizeDocumentTree(child)
			if err != nil {
				return nil, err
			}
			out[text] = normalized
		}
		return out, nil
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			normalized, err := normalizeDocumentTree(child)
			if err != nil {
				return nil, err
			}
			out[i] = normalized
		}
		return out, nil
	default:
		return value, nil
	}
}

// NormalizeFlatKeys 去掉空白键与空值，便于导入前清洗。
func NormalizeFlatKeys(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	out := make(map[string]string, len(in))
	for key, value := range in {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		out[key] = value
	}
	return out
}
