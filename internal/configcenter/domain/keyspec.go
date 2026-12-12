package domain

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"regexp"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/pkg/configjson"
)

// ReloadMode 是 CFG-02 的 reloadable 枚举（startup | hot）。
type ReloadMode string

const (
	// ReloadStartup 表示仅启动期读取，变更需重启。
	ReloadStartup ReloadMode = "startup"
	// ReloadHot 表示允许热更（仍须进入 HotKeys 白名单才实际热更）。
	ReloadHot ReloadMode = "hot"
)

// Valid 报告 ReloadMode 是否为已知值。
func (m ReloadMode) Valid() bool {
	switch m {
	case ReloadStartup, ReloadHot:
		return true
	default:
		return false
	}
}

// KeySpec 是代码侧声明的配置键契约（CFG-07：禁止硬编码，键必须声明
// owner、类型、默认值、校验规则与 reloadable）。
//
// 声明是唯一入口：管理面创建配置键、首次启动播种默认值（CC-F-44）与
// 双读校验（CC-F-42）都以 KeySpec 为基准；未声明的键拒绝写入。
type KeySpec struct {
	// Namespace 是配置命名空间，与 config_item.namespace 对齐。
	Namespace string
	// Key 是配置键（小写点分），与 config_item.key 对齐。
	Key string
	// ValueType 决定业务侧解码方式与默认值校验方式。
	ValueType ValueType
	// Default 是通用默认值；敏感键必须为空（密钥值不得出现在声明）。
	Default string
	// EnvDefaults 按环境名或环境组覆盖 Default；空值也可以是显式默认。
	EnvDefaults map[string]string
	// NoDefaultReason 标记有意不提供默认值并说明原因。
	NoDefaultReason string
	// Description 是用途说明，写入 config_item.description。
	Description string
	// Owner 是负责人或团队，写入 config_item.owner。
	Owner string
	// ReloadMode 是 CFG-02 reloadable(startup|hot)；空时由 Reloadable 推导。
	ReloadMode ReloadMode
	// Reloadable 是兼容布尔；与 ReloadMode 在 Validate 时互相同步（CC-R-09）。
	Reloadable bool
	// ExpiresAt 是可选治理到期日（UTC）；nil 表示无到期（CFG-02 expires_at）。
	ExpiresAt *time.Time
	// Sensitive 表示敏感项；M1 仅允许登记，不允许写入值（走 config_secret，M2）。
	Sensitive bool
	// Required 表示必须由配置中心提供；与 Default 互斥（有默认值就不算必填）。
	Required bool
	// Enum 是 string 类型的允许值集合；空表示不限制。
	Enum []string
	// MinInt / MaxInt 是 int 类型的闭区间上下界；nil 表示不限制。
	MinInt *int64
	MaxInt *int64
	// MinNumber / MaxNumber 是 number 类型的闭区间上下界；nil 表示不限制。
	MinNumber *float64
	MaxNumber *float64
	// Pattern 是 string 类型的正则约束；空表示不限制。
	Pattern string
	// ElementType 是 array 元素类型（仅标量）；仅 ValueTypeArray 有意义。
	ElementType ValueType
	// MapValueType 是 map 值类型（仅标量）；仅 ValueTypeMap 有意义。
	MapValueType ValueType
	// MinItems / MaxItems 是 array 长度闭区间；nil 表示不限制。
	MinItems *int
	MaxItems *int
	// UniqueItems 为 true 时按 canonical JSON 对 array 元素去重。
	UniqueItems bool
	// MinKeys / MaxKeys 是 map 键数量闭区间；nil 表示不限制。
	MinKeys *int
	MaxKeys *int
	// ObjectFields 是 object 子字段声明；仅 ValueTypeObject 有意义。
	ObjectFields []ObjectField
	// Deprecated 标记键已废弃；仅用于治理展示，不阻断读取。
	Deprecated bool
	// Group 是配置项页的分组。空值在 Normalize 时取键名最后一个点之前的部分。
	Group string
	// RelatedKeys 是开关打开后必须非空的关联键。仅 bool 键可声明。
	RelatedKeys []string
	// SecretRule 是敏感键生成规则；仅 Sensitive=true 时有意义（M2）。
	SecretRule *SecretRule
}

// ObjectField 是 object 类型的子字段声明（本期不嵌套 array/map/object）。
type ObjectField struct {
	Name      string
	ValueType ValueType
	Required  bool
	Enum      []string
	MinInt    *int64
	MaxInt    *int64
	MinNumber *float64
	MaxNumber *float64
	Pattern   string
}

// Validate 校验声明本身的一致性；装配期（Registry.Register）失败即拒绝启动。
func (s KeySpec) Validate() error {
	if !ValidNamespace(s.Namespace) {
		return fmt.Errorf("configcenter: invalid key spec namespace %q", s.Namespace)
	}
	if !ValidKey(s.Key) {
		return fmt.Errorf("configcenter: invalid key spec key %q", s.Key)
	}
	if !s.ValueType.Valid() {
		return fmt.Errorf("configcenter: key spec %s has invalid value_type %q", s.Key, s.ValueType)
	}
	if strings.TrimSpace(s.Description) == "" || len(s.Description) > MaxDescriptionLength {
		return fmt.Errorf("configcenter: key spec %s description is required and must not exceed %d bytes", s.Key, MaxDescriptionLength)
	}
	if strings.TrimSpace(s.Owner) == "" || len(s.Owner) > MaxOwnerLength {
		return fmt.Errorf("configcenter: key spec %s owner is required and must not exceed %d bytes", s.Key, MaxOwnerLength)
	}
	if s.Sensitive && (s.Default != "" || len(s.EnvDefaults) > 0) {
		return fmt.Errorf("configcenter: key spec %s is sensitive and must not carry defaults", s.Key)
	}
	if s.NoDefaultReason != "" && (s.Default != "" || len(s.EnvDefaults) > 0) {
		return fmt.Errorf("configcenter: key spec %s cannot combine defaults and no_default_reason", s.Key)
	}
	if s.Required && (s.Default != "" || len(s.EnvDefaults) > 0 || s.NoDefaultReason != "") {
		return fmt.Errorf("configcenter: key spec %s cannot be required and carry defaults", s.Key)
	}
	for env, value := range s.EnvDefaults {
		if !validDefaultEnvironment(env) {
			return fmt.Errorf("configcenter: key spec %s has unsupported default environment %q", s.Key, env)
		}
		raw, err := s.LegacyTextJSON(value)
		if err != nil {
			return fmt.Errorf("configcenter: key spec %s default for %s is invalid: %w", s.Key, env, err)
		}
		if err := s.ValidateValue(raw); err != nil {
			return fmt.Errorf("configcenter: key spec %s default for %s is invalid: %w", s.Key, env, err)
		}
	}
	if s.NoDefaultReason != "" && strings.TrimSpace(s.NoDefaultReason) != s.NoDefaultReason {
		return fmt.Errorf("configcenter: key spec %s no_default_reason must be trimmed", s.Key)
	}
	if s.SecretRule != nil {
		if !s.Sensitive {
			return fmt.Errorf("configcenter: key spec %s secret_rule requires sensitive=true", s.Key)
		}
		if err := s.SecretRule.Validate(); err != nil {
			return fmt.Errorf("configcenter: key spec %s: %w", s.Key, err)
		}
	}
	if len(s.Enum) > 0 {
		if s.ValueType != ValueTypeString {
			return fmt.Errorf("configcenter: key spec %s enum is only supported for string values", s.Key)
		}
		seen := make(map[string]struct{}, len(s.Enum))
		for _, allowed := range s.Enum {
			if allowed == "" {
				return fmt.Errorf("configcenter: key spec %s enum must not contain empty values", s.Key)
			}
			if _, dup := seen[allowed]; dup {
				return fmt.Errorf("configcenter: key spec %s enum contains duplicate %q", s.Key, allowed)
			}
			seen[allowed] = struct{}{}
		}
	}
	if len(s.Enum) > 0 && (s.MinInt != nil || s.MaxInt != nil || s.MinNumber != nil || s.MaxNumber != nil) {
		return fmt.Errorf("configcenter: key spec %s cannot combine enum and numeric bounds", s.Key)
	}
	if s.MinInt != nil || s.MaxInt != nil {
		if s.ValueType != ValueTypeInt {
			return fmt.Errorf("configcenter: key spec %s min/max is only supported for int values", s.Key)
		}
		if s.MinInt != nil && s.MaxInt != nil && *s.MinInt > *s.MaxInt {
			return fmt.Errorf("configcenter: key spec %s min must not exceed max", s.Key)
		}
	}
	if (s.MinNumber != nil || s.MaxNumber != nil) && (s.MinInt != nil || s.MaxInt != nil) {
		return fmt.Errorf("configcenter: key spec %s cannot mix integer and number bounds", s.Key)
	}
	if s.MinNumber != nil || s.MaxNumber != nil {
		if s.ValueType != ValueTypeNumber {
			return fmt.Errorf("configcenter: key spec %s min/max number is only supported for number values", s.Key)
		}
		if (s.MinNumber != nil && (math.IsNaN(*s.MinNumber) || math.IsInf(*s.MinNumber, 0))) ||
			(s.MaxNumber != nil && (math.IsNaN(*s.MaxNumber) || math.IsInf(*s.MaxNumber, 0))) {
			return fmt.Errorf("configcenter: key spec %s number bounds must be finite", s.Key)
		}
		if s.MinNumber != nil && s.MaxNumber != nil && *s.MinNumber > *s.MaxNumber {
			return fmt.Errorf("configcenter: key spec %s min number must not exceed max", s.Key)
		}
	}
	if s.Pattern != "" {
		if s.ValueType != ValueTypeString {
			return fmt.Errorf("configcenter: key spec %s pattern is only supported for string values", s.Key)
		}
		if _, err := regexp.Compile(s.Pattern); err != nil {
			return fmt.Errorf("configcenter: key spec %s has invalid pattern: %w", s.Key, err)
		}
	}
	if s.ReloadMode != "" && !s.ReloadMode.Valid() {
		return fmt.Errorf("configcenter: key spec %s reload_mode must be startup or hot, got %q",
			s.Key, s.ReloadMode)
	}
	if s.ReloadMode.Valid() && s.Reloadable != (s.ReloadMode == ReloadHot) {
		return fmt.Errorf("configcenter: key spec %s reload_mode=%q disagrees with reloadable=%v",
			s.Key, s.ReloadMode, s.Reloadable)
	}
	if s.ExpiresAt != nil && s.ExpiresAt.IsZero() {
		return fmt.Errorf("configcenter: key spec %s expires_at must not be zero time", s.Key)
	}
	if err := s.validateRelatedKeys(); err != nil {
		return err
	}
	if err := s.validateCompositeDeclaration(); err != nil {
		return err
	}
	if s.Default != "" {
		raw, err := s.LegacyTextJSON(s.Default)
		if err != nil {
			return fmt.Errorf("configcenter: key spec %s default is invalid: %w", s.Key, err)
		}
		if err := s.ValidateValue(raw); err != nil {
			return fmt.Errorf("configcenter: key spec %s default is invalid: %w", s.Key, err)
		}
	}
	return nil
}

// validateCompositeDeclaration 在装配期拒绝不完备的 array/map/object 声明。
func (s KeySpec) validateCompositeDeclaration() error {
	if err := validateNonNegCountBounds(s.Key, "min_items", "max_items", s.MinItems, s.MaxItems); err != nil {
		return err
	}
	if err := validateNonNegCountBounds(s.Key, "min_keys", "max_keys", s.MinKeys, s.MaxKeys); err != nil {
		return err
	}
	switch s.ValueType {
	case ValueTypeArray:
		if !s.ElementType.IsScalarValueType() {
			return fmt.Errorf("configcenter: key spec %s array requires element_type in {string,int,number,bool,duration}", s.Key)
		}
	case ValueTypeMap:
		if !s.MapValueType.IsScalarValueType() {
			return fmt.Errorf("configcenter: key spec %s map requires map_value_type in {string,int,number,bool,duration}", s.Key)
		}
	case ValueTypeObject:
		if len(s.ObjectFields) == 0 {
			return fmt.Errorf("configcenter: key spec %s object requires object_fields", s.Key)
		}
		seen := make(map[string]struct{}, len(s.ObjectFields))
		for _, field := range s.ObjectFields {
			if strings.TrimSpace(field.Name) == "" {
				return fmt.Errorf("configcenter: key spec %s object field name must not be empty", s.Key)
			}
			if _, dup := seen[field.Name]; dup {
				return fmt.Errorf("configcenter: key spec %s object field name %q is duplicate", s.Key, field.Name)
			}
			seen[field.Name] = struct{}{}
			if !field.ValueType.IsScalarValueType() {
				return fmt.Errorf("configcenter: key spec %s object field %q type %q must be scalar (nested array/map/object rejected)",
					s.Key, field.Name, field.ValueType)
			}
		}
	}
	return nil
}

// validateNonNegCountBounds 校验可选计数闭区间：非负，且同时设置时 min <= max。
func validateNonNegCountBounds(key, minName, maxName string, min, max *int) error {
	if min != nil && *min < 0 {
		return fmt.Errorf("configcenter: key spec %s %s must be non-negative", key, minName)
	}
	if max != nil && *max < 0 {
		return fmt.Errorf("configcenter: key spec %s %s must be non-negative", key, maxName)
	}
	if min != nil && max != nil && *min > *max {
		return fmt.Errorf("configcenter: key spec %s %s must not exceed %s", key, minName, maxName)
	}
	return nil
}

// LegacyTextJSON 将仍为 string 的默认值（Task 6 前）转为 JSON 字面量。
// string / duration 加 JSON 引号；空串变为 JSON ""；其余类型假定已是合法 JSON 文本。
func (s KeySpec) LegacyTextJSON(text string) (json.RawMessage, error) {
	if text == "" {
		switch s.ValueType {
		case ValueTypeString, ValueTypeDuration:
			return json.RawMessage(`""`), nil
		default:
			return nil, nil
		}
	}
	switch s.ValueType {
	case ValueTypeString, ValueTypeDuration:
		b, err := json.Marshal(text)
		if err != nil {
			return nil, err
		}
		return json.RawMessage(b), nil
	default:
		return json.RawMessage(text), nil
	}
}

// LegacyJSONText 将 ValueJSON 还原为 string API / 快照文本形式。
func (s KeySpec) LegacyJSONText(raw json.RawMessage) (string, error) {
	return LegacyDisplayText(s.ValueType, raw)
}

func validDefaultEnvironment(env string) bool {
	switch env {
	case EnvLocal, EnvDev, EnvTest, EnvStaging, EnvProd, "non-prod", "prod-like":
		return true
	default:
		return false
	}
}

// EffectiveReloadMode 返回规范化后的 reloadable 枚举。
func (s KeySpec) EffectiveReloadMode() ReloadMode {
	if s.ReloadMode.Valid() {
		return s.ReloadMode
	}
	if s.Reloadable {
		return ReloadHot
	}
	return ReloadStartup
}

// Normalize 将 ReloadMode 与 Reloadable 对齐（CC-R-09 / CFG-02）；登记前调用。
func (s *KeySpec) Normalize() error {
	switch {
	case s.ReloadMode == "":
		if s.Reloadable {
			s.ReloadMode = ReloadHot
		} else {
			s.ReloadMode = ReloadStartup
		}
	case s.ReloadMode.Valid():
		s.Reloadable = s.ReloadMode == ReloadHot
	default:
		return fmt.Errorf("configcenter: key spec %s reload_mode must be startup or hot, got %q",
			s.Key, s.ReloadMode)
	}
	s.Group = strings.TrimSpace(s.Group)
	if s.Group == "" {
		if dot := strings.LastIndex(s.Key, "."); dot > 0 {
			s.Group = s.Key[:dot]
		} else {
			s.Group = s.Key
		}
	}
	return nil
}

// validateRelatedKeys 检查关联键声明。运行期「开关为真时关联键非空」不在此处。
func (s KeySpec) validateRelatedKeys() error {
	if len(s.RelatedKeys) == 0 {
		return nil
	}
	if s.ValueType != ValueTypeBool {
		return fmt.Errorf("configcenter: key spec %s related_keys requires value_type bool", s.Key)
	}
	seen := make(map[string]struct{}, len(s.RelatedKeys))
	for _, related := range s.RelatedKeys {
		if !ValidKey(related) {
			return fmt.Errorf("configcenter: key spec %s has invalid related key %q", s.Key, related)
		}
		if related == s.Key {
			return fmt.Errorf("configcenter: key spec %s cannot relate to itself", s.Key)
		}
		if _, dup := seen[related]; dup {
			return fmt.Errorf("configcenter: key spec %s related_keys contains duplicate %q", s.Key, related)
		}
		seen[related] = struct{}{}
	}
	return nil
}

// ValidateValue 按 JSON 种类与声明约束校验一个配置值。
//
// 空 / nil 表示「未设置」，仅跳过类型解析；Required 的缺失由 Registry.ValidateValues
// 判定。敏感键的值一律拒绝（M1 不允许承载密钥值）。
func (s KeySpec) ValidateValue(raw json.RawMessage) error {
	if s.Sensitive {
		return fmt.Errorf("configcenter: %s is sensitive; values must be stored via config_secret (M2)", s.Key)
	}
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	switch s.ValueType {
	case ValueTypeString:
		return s.validateStringJSON(raw, s.Enum, s.Pattern)
	case ValueTypeInt:
		return s.validateIntJSON(raw, s.MinInt, s.MaxInt)
	case ValueTypeNumber:
		return s.validateNumberJSON(raw, s.MinNumber, s.MaxNumber)
	case ValueTypeBool:
		return validateBoolJSON(raw)
	case ValueTypeDuration:
		return validateDurationJSON(raw)
	case ValueTypeJSON:
		return jsonValid(raw)
	case ValueTypeArray:
		return s.validateArrayJSON(raw)
	case ValueTypeMap:
		return s.validateMapJSON(raw)
	case ValueTypeObject:
		return s.validateObjectJSON(raw)
	default:
		return fmt.Errorf("unsupported value_type %q", s.ValueType)
	}
}

func (s KeySpec) validateStringJSON(raw json.RawMessage, enum []string, pattern string) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("value is not a JSON string")
	}
	value, ok := tok.(string)
	if !ok {
		return fmt.Errorf("value is not a JSON string")
	}
	if err := ensureSingleJSONToken(dec); err != nil {
		return fmt.Errorf("value is not a JSON string")
	}
	if len(enum) > 0 && !contains(enum, value) {
		return fmt.Errorf("value %q is not in enum %v", value, enum)
	}
	if pattern != "" {
		re, err := regexp.Compile(pattern)
		if err != nil {
			return fmt.Errorf("invalid pattern: %w", err)
		}
		if !re.MatchString(value) {
			return fmt.Errorf("value %q does not match pattern %q", value, pattern)
		}
	}
	return nil
}

func (s KeySpec) validateIntJSON(raw json.RawMessage, minInt, maxInt *int64) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("value is not an integer")
	}
	num, ok := tok.(json.Number)
	if !ok {
		return fmt.Errorf("value is not an integer")
	}
	if err := ensureSingleJSONToken(dec); err != nil {
		return fmt.Errorf("value is not an integer")
	}
	// 拒绝带小数点或指数的 JSON number，仅接受整数字面量。
	if strings.ContainsAny(num.String(), ".eE") {
		return fmt.Errorf("value is not an integer")
	}
	value, err := num.Int64()
	if err != nil {
		return fmt.Errorf("value is not an integer")
	}
	if minInt != nil && value < *minInt {
		return fmt.Errorf("value %d is below min %d", value, *minInt)
	}
	if maxInt != nil && value > *maxInt {
		return fmt.Errorf("value %d exceeds max %d", value, *maxInt)
	}
	return nil
}

// ensureSingleJSONToken 拒绝首个 token 之后仍有内容（尾随垃圾）。
func ensureSingleJSONToken(dec *json.Decoder) error {
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("trailing JSON content")
	}
	return nil
}

func (s KeySpec) validateNumberJSON(raw json.RawMessage, minNumber, maxNumber *float64) error {
	var value float64
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("value is not a finite number")
	}
	if math.IsNaN(value) || math.IsInf(value, 0) {
		return fmt.Errorf("value is not a finite number")
	}
	// 拒绝非 number 的 JSON 种类（bool / string 等）。
	var probe any
	if err := json.Unmarshal(raw, &probe); err != nil {
		return fmt.Errorf("value is not a finite number")
	}
	switch probe.(type) {
	case float64:
		// encoding/json 将 number 解为 float64。
	default:
		return fmt.Errorf("value is not a finite number")
	}
	if minNumber != nil && value < *minNumber {
		return fmt.Errorf("value %g is below min %g", value, *minNumber)
	}
	if maxNumber != nil && value > *maxNumber {
		return fmt.Errorf("value %g exceeds max %g", value, *maxNumber)
	}
	return nil
}

func validateBoolJSON(raw json.RawMessage) error {
	var value bool
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("value is not a bool")
	}
	trimmed := bytes.TrimSpace(raw)
	if !bytes.Equal(trimmed, []byte("true")) && !bytes.Equal(trimmed, []byte("false")) {
		return fmt.Errorf("value is not a bool")
	}
	return nil
}

func validateDurationJSON(raw json.RawMessage) error {
	var value string
	if err := json.Unmarshal(raw, &value); err != nil {
		return fmt.Errorf("value is not a duration")
	}
	if _, err := time.ParseDuration(value); err != nil {
		return fmt.Errorf("value %q is not a duration", value)
	}
	return nil
}

func (s KeySpec) validateArrayJSON(raw json.RawMessage) error {
	if !s.ElementType.IsScalarValueType() {
		return fmt.Errorf("array element_type %q is unsupported", s.ElementType)
	}
	var elems []json.RawMessage
	if err := json.Unmarshal(raw, &elems); err != nil {
		return fmt.Errorf("value is not a JSON array")
	}
	if s.MinItems != nil && len(elems) < *s.MinItems {
		return fmt.Errorf("array length %d is below min_items %d", len(elems), *s.MinItems)
	}
	if s.MaxItems != nil && len(elems) > *s.MaxItems {
		return fmt.Errorf("array length %d exceeds max_items %d", len(elems), *s.MaxItems)
	}
	seen := make(map[string]struct{}, len(elems))
	for i, elem := range elems {
		if err := s.validateScalarByType(s.ElementType, elem, nil); err != nil {
			return fmt.Errorf("[%d]: %w", i, err)
		}
		if s.UniqueItems {
			canon, err := configjson.Canonical(elem)
			if err != nil {
				return fmt.Errorf("[%d]: %w", i, err)
			}
			key := string(canon)
			if _, dup := seen[key]; dup {
				return fmt.Errorf("[%d]: duplicate array item", i)
			}
			seen[key] = struct{}{}
		}
	}
	return nil
}

func (s KeySpec) validateMapJSON(raw json.RawMessage) error {
	if !s.MapValueType.IsScalarValueType() {
		return fmt.Errorf("map map_value_type %q is unsupported", s.MapValueType)
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("value is not a JSON object")
	}
	if s.MinKeys != nil && len(obj) < *s.MinKeys {
		return fmt.Errorf("map size %d is below min_keys %d", len(obj), *s.MinKeys)
	}
	if s.MaxKeys != nil && len(obj) > *s.MaxKeys {
		return fmt.Errorf("map size %d exceeds max_keys %d", len(obj), *s.MaxKeys)
	}
	for key, val := range obj {
		if key == "" {
			return fmt.Errorf("map key must not be empty")
		}
		if err := s.validateScalarByType(s.MapValueType, val, nil); err != nil {
			return fmt.Errorf("map[%q]: %w", key, err)
		}
	}
	return nil
}

func (s KeySpec) validateObjectJSON(raw json.RawMessage) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return fmt.Errorf("value is not a JSON object")
	}
	known := make(map[string]ObjectField, len(s.ObjectFields))
	for _, field := range s.ObjectFields {
		known[field.Name] = field
	}
	for key := range obj {
		if _, ok := known[key]; !ok {
			return fmt.Errorf("unknown object field %q", key)
		}
	}
	for _, field := range s.ObjectFields {
		val, ok := obj[field.Name]
		if !ok {
			if field.Required {
				return fmt.Errorf("missing required field %q", field.Name)
			}
			continue
		}
		if err := s.validateObjectField(field, val); err != nil {
			return fmt.Errorf("fields.%s: %w", field.Name, err)
		}
	}
	return nil
}

func (s KeySpec) validateObjectField(field ObjectField, raw json.RawMessage) error {
	constraints := &scalarConstraints{
		Enum:      field.Enum,
		MinInt:    field.MinInt,
		MaxInt:    field.MaxInt,
		MinNumber: field.MinNumber,
		MaxNumber: field.MaxNumber,
		Pattern:   field.Pattern,
	}
	return s.validateScalarByType(field.ValueType, raw, constraints)
}

type scalarConstraints struct {
	Enum      []string
	MinInt    *int64
	MaxInt    *int64
	MinNumber *float64
	MaxNumber *float64
	Pattern   string
}

func (s KeySpec) validateScalarByType(vt ValueType, raw json.RawMessage, c *scalarConstraints) error {
	if c == nil {
		c = &scalarConstraints{}
	}
	switch vt {
	case ValueTypeString:
		return s.validateStringJSON(raw, c.Enum, c.Pattern)
	case ValueTypeInt:
		return s.validateIntJSON(raw, c.MinInt, c.MaxInt)
	case ValueTypeNumber:
		return s.validateNumberJSON(raw, c.MinNumber, c.MaxNumber)
	case ValueTypeBool:
		return validateBoolJSON(raw)
	case ValueTypeDuration:
		return validateDurationJSON(raw)
	default:
		return fmt.Errorf("unsupported scalar value_type %q", vt)
	}
}

// ValidationJSON 把声明中的校验规则序列化为 config_item.validation_json。
//
// 无规则返回空串（落库为 NULL）；不包含默认值本身，避免重复存储。
func (s KeySpec) ValidationJSON() string {
	rules := make(map[string]any, 6)
	if len(s.Enum) > 0 {
		rules["enum"] = s.Enum
	}
	if s.MinInt != nil {
		rules["min"] = *s.MinInt
	}
	if s.MaxInt != nil {
		rules["max"] = *s.MaxInt
	}
	if s.MinNumber != nil {
		rules["min"] = *s.MinNumber
	}
	if s.MaxNumber != nil {
		rules["max"] = *s.MaxNumber
	}
	if s.Pattern != "" {
		rules["pattern"] = s.Pattern
	}
	if len(rules) == 0 {
		return ""
	}
	raw, err := json.Marshal(rules)
	if err != nil {
		return ""
	}
	return string(raw)
}

// contains 判断枚举是否包含目标值。
func contains(values []string, target string) bool {
	for _, value := range values {
		if value == target {
			return true
		}
	}
	return false
}
