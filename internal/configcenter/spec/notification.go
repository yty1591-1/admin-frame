package spec

import (
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	notificationconfig "github.com/admin-frame/admin-frame/internal/notification/config"
)

// notificationKeySpecs adapts declarations owned by the notification module.
//
// SMTP connection params stay ordinary keys; passwords and vendor credentials
// remain Sensitive. Vendor endpoint fine-tuning outside these keys stays deploy-side.
func notificationKeySpecs() []domain.KeySpec {
	return adaptFields(notificationconfig.FieldSpecs())
}
