package spec

import (
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	identityconfig "github.com/admin-frame/admin-frame/internal/identity/config"
)

// identityKeySpecs adapts declarations owned by the identity module.
//
// Exclusions: multi-version key rings (mfa.keys / subject.keys / previous_hash_keys),
// deploy identity/endpoints, derived values, and dynamic OAuth client_secret keys.
func identityKeySpecs() []domain.KeySpec {
	return adaptFields(identityconfig.FieldSpecs())
}
