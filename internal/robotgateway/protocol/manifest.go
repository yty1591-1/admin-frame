package protocol

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

var (
	// ErrNotManifest 表示帧不是 capability_manifest。
	ErrNotManifest = errors.New("robotgateway protocol: not capability_manifest")
	// ErrUnsupportedSchema 表示清单 schema 版本不受支持。
	ErrUnsupportedSchema = errors.New("robotgateway protocol: unsupported capability schema")
)

// SupportedSchema 是平台当前实现的清单契约版本。
const SupportedSchema = 1

// ManifestTopic 是清单中的一话题条目。
type ManifestTopic struct {
	// Name 是 ROS 话题名（如 /battery_state）。
	Name string
	// Type 是 ROS 消息类型；静态表未覆盖时为空。
	Type string
	// Dir 为 read（设备推送）或 write（平台可发布）。
	Dir string
	// Scope 是该条目需要的能力位，多位用 + 连接，- 表示不需要能力。
	Scope string
	// Present 为 true 在场 / false 明确缺失 / nil 未探测。
	Present *bool
	// HasName 表示条目名字合法；非法条目被跳过并记入 Issues。
	HasName bool
}

// ManifestService 是清单中的一服务条目。
type ManifestService struct {
	// Name 是 ROS 服务名（如 /stand_up）。
	Name string
	// Type 是 ROS 服务类型；静态表未覆盖时为空。
	Type string
	// Scope 是该条目需要的能力位，多位用 + 连接。
	Scope string
	// Entry 为 lan（本机与隧道都可调）或 tunnel（仅隧道可调）。
	Entry string
	// Present 为 true 在场 / false 明确缺失 / nil 未探测。
	Present *bool
	// HasName 表示条目名字合法；非法条目被跳过并记入 Issues。
	HasName bool
}

// ManifestExtension 是清单中的能力扩展开关。
type ManifestExtension struct {
	// ID 是扩展标识，固定为 motion / nav / voice / charge / skills。
	ID string
	// Available 表示该扩展在本设备可用。
	Available bool
}

// Manifest 是 capability_manifest 的解析结果。
type Manifest struct {
	// Schema 是清单契约版本。
	Schema int
	// Revision 是内容摘要，格式 fnv1a:<16 hex>；异常只记录不拒绝。
	Revision string
	// RevisionWellFormed 表示 Revision 符合契约要求的格式。
	RevisionWellFormed bool
	// Profile 应与 tunnel_hello.ros_profile 一致。
	Profile string
	// Topics 是话题条目。
	Topics []ManifestTopic
	// Services 是服务条目。
	Services []ManifestService
	// Extensions 是能力扩展开关。
	Extensions []ManifestExtension
	// Issues 是逐条记录的契约偏差，供日志与台账展示。
	Issues []string
}

type manifestTopicFrame struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Dir     string `json:"dir"`
	Scope   string `json:"scope"`
	Present *bool  `json:"present"`
}

type manifestServiceFrame struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Scope   string `json:"scope"`
	Entry   string `json:"entry"`
	Present *bool  `json:"present"`
}

type manifestExtensionFrame struct {
	ID        string `json:"id"`
	Available bool   `json:"available"`
}

type manifestFrame struct {
	Op         string                   `json:"op"`
	Schema     *int                     `json:"schema"`
	Revision   *string                  `json:"revision"`
	Profile    *string                  `json:"profile"`
	Topics     []manifestTopicFrame     `json:"topics"`
	Services   []manifestServiceFrame   `json:"services"`
	Extensions []manifestExtensionFrame `json:"extensions"`
}

// ParseManifest 解析 capability_manifest。
//
// schema 不受支持时返回 ErrUnsupportedSchema：此时按旧格式装载授权
// 可能把平台不认识的能力位下发出去，属于必须拒绝的边界。
func ParseManifest(payload []byte) (Manifest, error) {
	var frame manifestFrame
	if err := json.Unmarshal(payload, &frame); err != nil {
		return Manifest{}, errors.New("robotgateway protocol: malformed capability_manifest")
	}
	if frame.Op != "capability_manifest" {
		return Manifest{}, ErrNotManifest
	}
	manifest := Manifest{Schema: SupportedSchema}
	if frame.Schema != nil {
		manifest.Schema = *frame.Schema
	}
	if manifest.Schema != SupportedSchema {
		return Manifest{}, ErrUnsupportedSchema
	}

	switch {
	case frame.Revision == nil || strings.TrimSpace(*frame.Revision) == "":
		manifest.Issues = append(manifest.Issues, "capability_manifest revision missing")
	default:
		manifest.Revision = strings.TrimSpace(*frame.Revision)
		if ValidRevision(manifest.Revision) {
			manifest.RevisionWellFormed = true
		} else {
			manifest.Issues = append(manifest.Issues, "capability_manifest revision malformed: "+manifest.Revision)
		}
	}

	if frame.Profile != nil {
		manifest.Profile = strings.TrimSpace(*frame.Profile)
	}

	for _, topic := range frame.Topics {
		name := strings.TrimSpace(topic.Name)
		entry := ManifestTopic{
			Name: name, Type: strings.TrimSpace(topic.Type),
			Dir: strings.TrimSpace(topic.Dir), Scope: strings.TrimSpace(topic.Scope),
			Present: topic.Present, HasName: name != "",
		}
		if !entry.HasName {
			manifest.Issues = append(manifest.Issues, "capability_manifest topic without name")
			continue
		}
		manifest.Topics = append(manifest.Topics, entry)
	}
	for _, service := range frame.Services {
		name := strings.TrimSpace(service.Name)
		entry := ManifestService{
			Name: name, Type: strings.TrimSpace(service.Type),
			Scope: strings.TrimSpace(service.Scope), Entry: strings.TrimSpace(service.Entry),
			Present: service.Present, HasName: name != "",
		}
		if !entry.HasName {
			manifest.Issues = append(manifest.Issues, "capability_manifest service without name")
			continue
		}
		manifest.Services = append(manifest.Services, entry)
	}
	for _, extension := range frame.Extensions {
		id := strings.TrimSpace(extension.ID)
		if id == "" {
			manifest.Issues = append(manifest.Issues, "capability_manifest extension without id")
			continue
		}
		manifest.Extensions = append(manifest.Extensions, ManifestExtension{ID: id, Available: extension.Available})
	}
	return manifest, nil
}

// CandidateScopes 返回清单条目声明的全部能力位，去重并按字典序排列。
//
// 只做「收集」不做「裁决」：候选集与平台授权目录求交由 app 层负责，
// 这样清单里出现平台不认识的 scope 不会被静默当成合法授权。
func (m Manifest) CandidateScopes() []string {
	seen := make(map[string]struct{})
	collect := func(scope string) {
		for _, part := range strings.Split(scope, "+") {
			name := strings.TrimSpace(part)
			if name == "" || name == "-" {
				continue
			}
			seen[name] = struct{}{}
		}
	}
	for _, topic := range m.Topics {
		collect(topic.Scope)
	}
	for _, service := range m.Services {
		collect(service.Scope)
	}
	out := make([]string, 0, len(seen))
	for name := range seen {
		out = append(out, name)
	}
	sort.Strings(out)
	return out
}

// ReadTopics 返回清单中 dir=read 的话题名，按字典序排列。
//
// 订阅白名单的唯一权威来源：凭 ROS 经验猜名字会得到 not_found，
// 因此平台侧只允许订阅这里出现过的名字。
func (m Manifest) ReadTopics() []string {
	out := make([]string, 0, len(m.Topics))
	for _, topic := range m.Topics {
		if strings.EqualFold(topic.Dir, "read") {
			out = append(out, topic.Name)
		}
	}
	sort.Strings(out)
	return out
}

// HasReadTopic 判断话题是否在清单的只读集合内。
func (m Manifest) HasReadTopic(name string) bool {
	name = strings.TrimSpace(name)
	for _, topic := range m.Topics {
		if topic.Name == name && strings.EqualFold(topic.Dir, "read") {
			return true
		}
	}
	return false
}

// ValidRevision 校验清单摘要格式：`fnv1a:` + 16 位小写十六进制。
func ValidRevision(revision string) bool {
	const prefix = "fnv1a:"
	revision = strings.TrimSpace(revision)
	if !strings.HasPrefix(revision, prefix) {
		return false
	}
	digest := revision[len(prefix):]
	if len(digest) != 16 {
		return false
	}
	for _, ch := range digest {
		if (ch < '0' || ch > '9') && (ch < 'a' || ch > 'f') {
			return false
		}
	}
	return true
}
