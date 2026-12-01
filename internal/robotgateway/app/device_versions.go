package app

import (
	"context"
	"errors"
	"strings"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// maxVersionPageSize 是台账列表单页上限。
//
// 与设备列表同口径：上限只防「一次拉全表」，不表达业务语义。
const maxVersionPageSize = 100

// DeviceVersionService 是 A 端设备版本台账的只读用例。
//
// 只读：台账数据由隧道进程在设备登录时写穿（app.DeviceFirmwareLedger），
// 管理面不得直接写入，否则会出现「平台改了版本、设备下次登录又覆盖」的假象。
type DeviceVersionService struct {
	ledger domain.DeviceLedgerRepository
}

// NewDeviceVersionService 构造台账查询用例。
func NewDeviceVersionService(ledger domain.DeviceLedgerRepository) (*DeviceVersionService, error) {
	if ledger == nil {
		return nil, errors.New("robotgateway: device ledger repository required")
	}
	return &DeviceVersionService{ledger: ledger}, nil
}

// Get 查询单台设备的版本台账。
func (s *DeviceVersionService) Get(ctx context.Context, robotID string) (domain.DeviceLedgerEntry, error) {
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return domain.DeviceLedgerEntry{}, domain.ErrLedgerEntryNotFound
	}
	return s.ledger.Get(ctx, robotID)
}

// List 分页查询台账；limit 非法时取默认值，确保查询有界。
func (s *DeviceVersionService) List(ctx context.Context, filter domain.DeviceLedgerFilter) ([]domain.DeviceLedgerEntry, int, error) {
	if filter.Limit <= 0 || filter.Limit > maxVersionPageSize {
		filter.Limit = defaultVersionPageSize(filter.Limit)
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	return s.ledger.List(ctx, filter)
}

// Distribution 返回 profile × 固件版本的设备数分布，供灰度决策。
func (s *DeviceVersionService) Distribution(ctx context.Context) ([]domain.DeviceLedgerBucket, error) {
	return s.ledger.Distribution(ctx)
}

func defaultVersionPageSize(requested int) int {
	if requested > maxVersionPageSize {
		return maxVersionPageSize
	}
	return 20
}
