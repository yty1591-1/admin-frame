package domain

import (
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"
)

// SN 规范对齐 ros_gateway docs/operations/sn-provisioning.md。

const (
	// BrandXS 是当前已登记品牌段。
	BrandXS = "XS"
	// SNLength 是机器可读 SN 总长度（14 位正文 + 2 位校验）。
	SNLength = 16
	// SNBodyLength 是不含校验位的正文长度。
	SNBodyLength = 14
	// DevModelCode 是开发专用型号段，仅允许显式放行。
	DevModelCode = "DEV"
	// DefaultDeviceProfile 是 model_code 发号且未传 profile 时的默认能力档。
	DefaultDeviceProfile = "rk3588"
)

var (
	// ErrInvalidSN 表示 SN 格式、结构或校验位非法。
	ErrInvalidSN = errors.New("robotgateway: invalid sn")
	// ErrInvalidModelCode 表示型号段不符合 <形态族><载荷级><代次>。
	ErrInvalidModelCode = errors.New("robotgateway: invalid model code")
	// ErrSNExhausted 表示同型号同周流水号已用尽。
	ErrSNExhausted = errors.New("robotgateway: sn serial exhausted")
)

// snAlphabet 是 Crockford Base32（去掉 I/L/O/U）。
const snAlphabet = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var snAlphabetIndex = func() [256]int {
	var table [256]int
	for i := range table {
		table[i] = -1
	}
	for i := 0; i < len(snAlphabet); i++ {
		table[snAlphabet[i]] = i
	}
	return table
}()

var registeredBrands = map[string]struct{}{BrandXS: {}}

var modelFamilies = map[byte]struct{}{
	'R': {}, 'Q': {}, 'A': {}, 'H': {}, 'M': {},
}

// NormalizeSN 归一化输入：大写、I/L→1、O→0、去掉分隔符与空白。
func NormalizeSN(raw string) string {
	var b strings.Builder
	b.Grow(len(raw))
	for _, ch := range raw {
		switch ch {
		case 'i', 'I', 'l', 'L':
			b.WriteByte('1')
		case 'o', 'O':
			b.WriteByte('0')
		case '-', '_', ':', ' ', '\t', '\r', '\n':
			continue
		default:
			if (ch >= '0' && ch <= '9') || (ch >= 'a' && ch <= 'z') || (ch >= 'A' && ch <= 'Z') {
				b.WriteRune(unicode.ToUpper(ch))
			} else {
				b.WriteRune(ch)
			}
		}
	}
	return b.String()
}

// ParseModelCode 解析型号段 <形态族><载荷级><代次>；拒绝 DEV 与未登记形态族。
func ParseModelCode(raw string) (string, error) {
	code := strings.ToUpper(strings.TrimSpace(raw))
	if len(code) != 3 {
		return "", ErrInvalidModelCode
	}
	if code == DevModelCode {
		return "", ErrInvalidModelCode
	}
	if _, ok := modelFamilies[code[0]]; !ok {
		return "", ErrInvalidModelCode
	}
	class := code[1] - '0'
	gen := code[2] - '0'
	if code[1] < '1' || code[1] > '7' || class < 1 || class > 7 {
		return "", ErrInvalidModelCode
	}
	if code[2] < '1' || code[2] > '9' || gen < 1 || gen > 9 {
		return "", ErrInvalidModelCode
	}
	return code, nil
}

// ISOYearWeek 返回 UTC 下的 ISO 年周 YYWW。
func ISOYearWeek(now time.Time) string {
	year, week := now.UTC().ISOWeek()
	return fmt.Sprintf("%02d%02d", year%100, week)
}

// CheckDigits 计算正文 14 位的两位校验数字（ISO 7064 MOD 97-10 变体）。
func CheckDigits(body string) (string, error) {
	if len(body) != SNBodyLength {
		return "", ErrInvalidSN
	}
	var value int
	for i := 0; i < len(body); i++ {
		idx := snAlphabetIndex[body[i]]
		if idx < 0 {
			return "", ErrInvalidSN
		}
		value = (value*32 + idx) % 97
	}
	return fmt.Sprintf("%02d", (1+97-(value*100)%97)%97), nil
}

// ComposeSN 把 14 位正文拼上校验位。
func ComposeSN(body string) (string, error) {
	check, err := CheckDigits(body)
	if err != nil {
		return "", err
	}
	return body + check, nil
}

// ParseSN 归一化并校验完整 SN；allowDev 为 false 时拒绝 DEV 型号段。
func ParseSN(raw string, allowDev bool) (string, error) {
	sn := NormalizeSN(raw)
	if sn == "" {
		return "", ErrInvalidSN
	}
	if sn == "SN-UNCONFIGURED" {
		return "", ErrInvalidSN
	}
	if len(sn) != SNLength {
		return "", ErrInvalidSN
	}
	for i := 0; i < len(sn); i++ {
		if snAlphabetIndex[sn[i]] < 0 {
			return "", ErrInvalidSN
		}
	}
	body := sn[:SNBodyLength]
	check := sn[SNBodyLength:]
	if !isDigits(check) {
		return "", ErrInvalidSN
	}
	if err := validateSNBody(body, allowDev); err != nil {
		return "", err
	}
	expect, err := CheckDigits(body)
	if err != nil || expect != check {
		return "", ErrInvalidSN
	}
	return sn, nil
}

func validateSNBody(body string, allowDev bool) error {
	if len(body) != SNBodyLength {
		return ErrInvalidSN
	}
	brand := body[0:2]
	if _, ok := registeredBrands[brand]; !ok {
		return ErrInvalidSN
	}
	model := body[2:5]
	if model == DevModelCode {
		if !allowDev {
			return ErrInvalidSN
		}
	} else if _, err := ParseModelCode(model); err != nil {
		return ErrInvalidSN
	}
	yearWeek := body[5:9]
	serial := body[9:14]
	if !isDigits(yearWeek) || !isDigits(serial) {
		return ErrInvalidSN
	}
	week := int(yearWeek[2]-'0')*10 + int(yearWeek[3]-'0')
	if week < 1 || week > 53 {
		return ErrInvalidSN
	}
	return nil
}

// ModelCodeFromRobotID 从 robot_id / SN 提取型号段（归一化后第 3～5 位）。
// 不校验校验位；长度不是 16 或型号段非法时返回 false。
func ModelCodeFromRobotID(robotID string) (string, bool) {
	sn := NormalizeSN(robotID)
	if len(sn) != SNLength {
		return "", false
	}
	code := sn[2:5]
	if code == DevModelCode {
		return code, true
	}
	parsed, err := ParseModelCode(code)
	if err != nil {
		return "", false
	}
	return parsed, true
}

// BuildSN 按品牌/型号/年周/流水组装完整 SN。
func BuildSN(modelCode, yearWeek string, serial int) (string, error) {
	model, err := ParseModelCode(modelCode)
	if err != nil {
		return "", err
	}
	if len(yearWeek) != 4 || !isDigits(yearWeek) {
		return "", ErrInvalidSN
	}
	week := int(yearWeek[2]-'0')*10 + int(yearWeek[3]-'0')
	if week < 1 || week > 53 {
		return "", ErrInvalidSN
	}
	if serial < 1 || serial > 99999 {
		return "", ErrSNExhausted
	}
	body := fmt.Sprintf("%s%s%s%05d", BrandXS, model, yearWeek, serial)
	return ComposeSN(body)
}

func isDigits(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		if value[i] < '0' || value[i] > '9' {
			return false
		}
	}
	return true
}
