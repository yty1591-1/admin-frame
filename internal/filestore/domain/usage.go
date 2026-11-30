package domain

import (
	"fmt"
	"strings"
	"time"
)

// QuotaResource 是存储类配额的统一资源键（docs/design/filestore/filestore.md §6.1）。
//
// 用字节而不是 MB：与 file_object.size_bytes 同单位，套餐物化后不会
// 产生换算与对账误差。禁止两种键并存。
const QuotaResource = "storage.bytes"

// QuotaUnlimited 表示不限量的配额取值（与租户域保持一致）。
const QuotaUnlimited int64 = -1

// Usage 是租户存储用量聚合（file_tenant_usage）。
//
// 与 tenant_quota 分表：配额表只定义「上限是多少」，每次上传都变的
// 用量混进去会让缓存与审计同时失效（docs/design/filestore/filestore.md §11.3）。
type Usage struct {
	// TenantID 租户标识。
	TenantID string
	// UsedBytes 已占用字节（预占 + 实际）。
	UsedBytes int64
	// FileCount 对象计数，仅用于报表。
	FileCount int64
	// UpdatedAt 最近更新时间。
	UpdatedAt time.Time
}

// NewUsage 构造用量记录。
func NewUsage(tenantID string, usedBytes, fileCount int64, now time.Time) (Usage, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return Usage{}, fmt.Errorf("%w: tenant id is required", ErrInvalidArgument)
	}
	if usedBytes < 0 {
		return Usage{}, fmt.Errorf("%w: used bytes must not be negative", ErrInvalidArgument)
	}
	if fileCount < 0 {
		return Usage{}, fmt.Errorf("%w: file count must not be negative", ErrInvalidArgument)
	}
	return Usage{TenantID: tenant, UsedBytes: usedBytes, FileCount: fileCount, UpdatedAt: now.UTC()}, nil
}

// Validate 校验用量记录自洽性。
func (u Usage) Validate() error {
	if strings.TrimSpace(u.TenantID) == "" {
		return fmt.Errorf("%w: tenant id is required", ErrInvalidArgument)
	}
	if u.UsedBytes < 0 || u.FileCount < 0 {
		return fmt.Errorf("%w: usage must not be negative", ErrInvalidArgument)
	}
	if u.UpdatedAt.IsZero() {
		return fmt.Errorf("%w: updated at is required", ErrInvalidArgument)
	}
	return nil
}

// QuotaCheck 判定「预占后是否超限」。
//
// 语义（docs/design/filestore/filestore.md §6.2 三步）：预留 = used + declared；
//   - limit 为 QuotaUnlimited 时永不超限；
//   - limit <= 0（含未配置）时按 0 处理——未设上限不等于无限，
//     而是「没有余量」，这是 fail-closed 的选择（对齐 ENT-14）。
//
// 该判定必须在与「累加用量」同一事务内执行（见 ports.go 的
// UsageRepository.Reserve），否则多副本并发签票据会集体穿透限额。
func QuotaCheck(used, limit, declared int64) error {
	if limit == QuotaUnlimited {
		return nil
	}
	if declared <= 0 {
		return fmt.Errorf("%w: declared size must be positive", ErrSizeRejected)
	}
	projected := used + declared
	if projected < used {
		// 溢出保护：used + declared 溢出说明数据已损坏，不能当作「有余量」。
		return fmt.Errorf("%w: usage overflow", ErrQuotaExceeded)
	}
	if projected > limit {
		return fmt.Errorf("%w: %d + %d > %d", ErrQuotaExceeded, used, declared, limit)
	}
	return nil
}

// UsageDelta 计算 complete 阶段的配额差额（actual - declared）。
//
// 差额可为负（客户端声明比实际大）。结果本身不做下限截断：是否会把
// used_bytes 减成负数由仓储的 SQL 保证（`GREATEST(used_bytes + ?, 0)`），
// 领域层算出「真实差额」比替仓储兜底更清晰。
func UsageDelta(declared, actual int64) int64 {
	return actual - declared
}

// ApplyDelta 把差额应用到用量上，并保证不会为负。
//
// 用于内存仓储与测试；真实仓储用单条原子 SQL 完成同样的语义
// （避免「读-改-写」在并发下丢更新）。
func (u *Usage) ApplyDelta(delta int64, now time.Time) {
	if u == nil {
		return
	}
	u.UsedBytes += delta
	if u.UsedBytes < 0 {
		u.UsedBytes = 0
	}
	u.UpdatedAt = now.UTC()
}

// Release 释放整个对象占用的字节（purge / rejected / expired）。
func (u *Usage) Release(size int64, now time.Time) {
	if u == nil || size <= 0 {
		return
	}
	u.ApplyDelta(-size, now)
	u.FileCount--
	if u.FileCount < 0 {
		u.FileCount = 0
	}
}

// ProjectedBytes 返回按声明大小预占后的总量（报表与指标用）。
func (u Usage) ProjectedBytes(declared int64) int64 {
	return u.UsedBytes + declared
}
