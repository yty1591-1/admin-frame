package spec

import (
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	tenantconfig "github.com/admin-frame/admin-frame/internal/tenant/config"
)

// tenantKeySpecs adapts declarations owned by the tenant module.
func tenantKeySpecs() []domain.KeySpec {
	return adaptFields(tenantconfig.FieldSpecs())
}
