package spec

import (
	"github.com/admin-frame/admin-frame/internal/audit/config"
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
)

// auditKeySpecs adapts declarations owned by the audit module.
func auditKeySpecs() []domain.KeySpec {
	return adaptFields(config.FieldSpecs())
}
