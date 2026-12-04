package domain

import (
	"context"
	"errors"
	"strings"
)

var (
	// ErrModelNotFound 表示型号段未在 Registry 登记。
	ErrModelNotFound = errors.New("robotgateway: device model not found")
	// ErrInvalidDeviceModel 表示型号目录条目非法。
	ErrInvalidDeviceModel = errors.New("robotgateway: invalid device model")
)

// DeviceModelStatus 是型号目录条目状态。
type DeviceModelStatus string

const (
	// DeviceModelActive 表示可发号。
	DeviceModelActive DeviceModelStatus = "active"
	// DeviceModelRetired 表示停产占用，禁止新发号（预留给后续 CRUD）。
	DeviceModelRetired DeviceModelStatus = "retired"
)

// DeviceModel 是 Registry 中的型号目录条目（model_code ↔ 市场名）。
//
// 当前由 BuiltinDeviceModels 内置；后续 A 端 CRUD 应通过 ModelCatalog
// 持久化实现替换内置表，不改变发号与校验调用点。
type DeviceModel struct {
	Code           string
	Name           string
	DefaultProfile string
	Status         DeviceModelStatus
}

// Validate 校验型号目录条目。
func (m DeviceModel) Validate() error {
	if _, err := ParseModelCode(m.Code); err != nil {
		return ErrInvalidDeviceModel
	}
	if strings.TrimSpace(m.Name) == "" {
		return ErrInvalidDeviceModel
	}
	if m.Status != DeviceModelActive && m.Status != DeviceModelRetired {
		return ErrInvalidDeviceModel
	}
	profile := strings.TrimSpace(m.DefaultProfile)
	if profile == "" {
		return ErrInvalidDeviceModel
	}
	return nil
}

// Allocatable 表示该型号当前是否允许发号。
func (m DeviceModel) Allocatable() bool {
	return m.Status == DeviceModelActive
}

// ModelCatalog 是型号目录（只读查询面；写操作留给后续 A 端 CRUD）。
type ModelCatalog interface {
	Get(ctx context.Context, modelCode string) (DeviceModel, error)
	List(ctx context.Context) ([]DeviceModel, error)
}

// BuiltinDeviceModels 返回暂时内置的量产型号（四足导盲 / 消防 / 展示）。
//
// 型号段按 sn-provisioning §2.4 结构分配，且彼此不复用：
//   - Q21：四足导盲（≤20 kg · 第 1 代）
//   - Q31：四足展示（≤50 kg · 第 1 代）
//   - Q41：四足消防（≤100 kg · 第 1 代）
func BuiltinDeviceModels() []DeviceModel {
	return []DeviceModel{
		{Code: "Q21", Name: "四足导盲", DefaultProfile: DefaultDeviceProfile, Status: DeviceModelActive},
		{Code: "Q31", Name: "四足展示", DefaultProfile: DefaultDeviceProfile, Status: DeviceModelActive},
		{Code: "Q41", Name: "四足消防", DefaultProfile: DefaultDeviceProfile, Status: DeviceModelActive},
	}
}
