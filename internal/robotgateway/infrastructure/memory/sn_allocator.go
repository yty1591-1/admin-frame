package memory

import (
	"context"
	"strings"
	"sync"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// SNAllocator 是进程内 SN 流水分配器。
type SNAllocator struct {
	mu       sync.Mutex
	counters map[string]int
}

// NewSNAllocator 构造内存发号器。
func NewSNAllocator() *SNAllocator {
	return &SNAllocator{counters: make(map[string]int)}
}

// NextSerial 递增并返回新流水号。
func (a *SNAllocator) NextSerial(ctx context.Context, modelCode, yearWeek string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	modelCode = strings.ToUpper(strings.TrimSpace(modelCode))
	yearWeek = strings.TrimSpace(yearWeek)
	if modelCode == "" || yearWeek == "" {
		return 0, domain.ErrInvalidModelCode
	}
	key := modelCode + "\x00" + yearWeek
	a.mu.Lock()
	defer a.mu.Unlock()
	next := a.counters[key] + 1
	if next > 99999 {
		return 0, domain.ErrSNExhausted
	}
	a.counters[key] = next
	return next, nil
}

var _ domain.SNAllocator = (*SNAllocator)(nil)
