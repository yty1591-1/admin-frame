package app

import (
	"strings"
	"unicode/utf8"

	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// auditReasonMaxRunes 是写操作原因的上限（admin-console-api §2.6）。
const auditReasonMaxRunes = 500

// normalizeAuditReason 校验写操作原因。
//
// 去首尾空白后必须非空，且不超过 500 个字符。
func normalizeAuditReason(reason string) (string, error) {
	value := strings.TrimSpace(reason)
	if value == "" {
		return "", apperr.BadRequest("reason is required")
	}
	if utf8.RuneCountInString(value) > auditReasonMaxRunes {
		return "", apperr.BadRequest("reason must be at most 500 characters")
	}
	return value, nil
}
