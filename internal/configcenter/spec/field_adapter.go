package spec

import (
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	"github.com/admin-frame/admin-frame/pkg/configspec"
)

func adaptFields(fields []configspec.Field) []domain.KeySpec {
	adapted := make([]domain.KeySpec, 0, len(fields))
	for _, field := range fields {
		adapted = append(adapted, domain.KeySpec{
			Namespace:       field.Namespace,
			Key:             field.Key,
			ValueType:       domain.ValueType(field.ValueType),
			Default:         field.Default,
			EnvDefaults:     field.EnvDefaults,
			NoDefaultReason: field.NoDefaultReason,
			Description:     field.Description,
			Owner:           field.Owner,
			Reloadable:      field.Reloadable,
			Sensitive:       field.Sensitive,
			Required:        field.Required,
			Enum:            field.Enum,
			MinInt:          field.MinInt,
			MaxInt:          field.MaxInt,
			MinNumber:       field.MinNumber,
			MaxNumber:       field.MaxNumber,
			Pattern:         field.Pattern,
		})
	}
	return adapted
}
