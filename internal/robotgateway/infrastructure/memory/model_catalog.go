package memory

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// ModelCatalog 是型号目录的内存实现（当前承载内置型号；后续可换持久化）。
type ModelCatalog struct {
	mu     sync.RWMutex
	byCode map[string]domain.DeviceModel
}

// NewModelCatalog 用给定种子构造目录；空种子时回退到 BuiltinDeviceModels。
func NewModelCatalog(seed []domain.DeviceModel) (*ModelCatalog, error) {
	if len(seed) == 0 {
		seed = domain.BuiltinDeviceModels()
	}
	c := &ModelCatalog{byCode: make(map[string]domain.DeviceModel, len(seed))}
	for _, model := range seed {
		model.Code = strings.ToUpper(strings.TrimSpace(model.Code))
		model.Name = strings.TrimSpace(model.Name)
		model.DefaultProfile = strings.TrimSpace(model.DefaultProfile)
		if model.DefaultProfile == "" {
			model.DefaultProfile = domain.DefaultDeviceProfile
		}
		if err := model.Validate(); err != nil {
			return nil, err
		}
		if _, exists := c.byCode[model.Code]; exists {
			return nil, domain.ErrInvalidDeviceModel
		}
		c.byCode[model.Code] = model
	}
	return c, nil
}

// Get 按型号段查询。
func (c *ModelCatalog) Get(ctx context.Context, modelCode string) (domain.DeviceModel, error) {
	if err := ctx.Err(); err != nil {
		return domain.DeviceModel{}, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	model, ok := c.byCode[strings.ToUpper(strings.TrimSpace(modelCode))]
	if !ok {
		return domain.DeviceModel{}, domain.ErrModelNotFound
	}
	return model, nil
}

// List 返回按 model_code 升序的全部型号。
func (c *ModelCatalog) List(ctx context.Context) ([]domain.DeviceModel, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]domain.DeviceModel, 0, len(c.byCode))
	for _, model := range c.byCode {
		out = append(out, model)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	return out, nil
}

var _ domain.ModelCatalog = (*ModelCatalog)(nil)
