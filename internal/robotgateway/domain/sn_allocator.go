package domain

import "context"

// SNAllocator 按型号段 + ISO 年周原子分配流水号（1..99999）。
type SNAllocator interface {
	NextSerial(ctx context.Context, modelCode, yearWeek string) (int, error)
}
