package memory

import (
	"context"
	"sort"
	"strings"
	"sync"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// DeviceLedgerRepository 在内存中维护设备版本台账（单测与本地开发）。
type DeviceLedgerRepository struct {
	mu      sync.RWMutex
	entries map[string]domain.DeviceLedgerEntry
}

// NewDeviceLedgerRepository 构造内存版台账仓储。
func NewDeviceLedgerRepository() *DeviceLedgerRepository {
	return &DeviceLedgerRepository{entries: make(map[string]domain.DeviceLedgerEntry)}
}

// Upsert 覆盖写入设备的最近一次版本信息。
func (r *DeviceLedgerRepository) Upsert(ctx context.Context, entry domain.DeviceLedgerEntry) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := entry.Validate(); err != nil {
		return err
	}
	entry.RobotID = strings.TrimSpace(entry.RobotID)
	if entry.Issues != nil {
		issues := make([]string, len(entry.Issues))
		copy(issues, entry.Issues)
		entry.Issues = issues
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.entries[entry.RobotID] = entry
	return nil
}

// Get 按 robot_id 查询台账条目。
func (r *DeviceLedgerRepository) Get(ctx context.Context, robotID string) (domain.DeviceLedgerEntry, error) {
	if err := ctx.Err(); err != nil {
		return domain.DeviceLedgerEntry{}, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	entry, ok := r.entries[strings.TrimSpace(robotID)]
	if !ok {
		return domain.DeviceLedgerEntry{}, domain.ErrLedgerEntryNotFound
	}
	if entry.Issues != nil {
		issues := make([]string, len(entry.Issues))
		copy(issues, entry.Issues)
		entry.Issues = issues
	}
	return entry, nil
}

// List 按过滤条件分页查询，返回总数不受分页限制。
func (r *DeviceLedgerRepository) List(ctx context.Context, filter domain.DeviceLedgerFilter) ([]domain.DeviceLedgerEntry, int, error) {
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	profile := strings.TrimSpace(filter.ROSProfile)
	version := strings.TrimSpace(filter.FirmwareVersion)

	r.mu.RLock()
	matched := make([]domain.DeviceLedgerEntry, 0, len(r.entries))
	for _, entry := range r.entries {
		if profile != "" && entry.ROSProfile != profile {
			continue
		}
		if version != "" && entry.FirmwareVersion != version {
			continue
		}
		matched = append(matched, entry)
	}
	r.mu.RUnlock()

	sort.Slice(matched, func(i, j int) bool { return matched[i].RobotID < matched[j].RobotID })
	total := len(matched)
	start := filter.Offset
	if start > total {
		start = total
	}
	end := total
	if filter.Limit > 0 && start+filter.Limit < total {
		end = start + filter.Limit
	}
	return matched[start:end], total, nil
}

// Distribution 返回 profile × 固件版本的设备数分布。
func (r *DeviceLedgerRepository) Distribution(ctx context.Context) ([]domain.DeviceLedgerBucket, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r.mu.RLock()
	type key struct {
		profile string
		version string
		known   bool
	}
	counts := make(map[key]int, len(r.entries))
	for _, entry := range r.entries {
		counts[key{profile: entry.ROSProfile, version: entry.FirmwareVersion, known: entry.FirmwareKnown}]++
	}
	r.mu.RUnlock()

	out := make([]domain.DeviceLedgerBucket, 0, len(counts))
	for k, count := range counts {
		out = append(out, domain.DeviceLedgerBucket{
			ROSProfile: k.profile, FirmwareVersion: k.version, FirmwareKnown: k.known, Count: count,
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count != out[j].Count {
			return out[i].Count > out[j].Count
		}
		if out[i].ROSProfile != out[j].ROSProfile {
			return out[i].ROSProfile < out[j].ROSProfile
		}
		return out[i].FirmwareVersion < out[j].FirmwareVersion
	})
	return out, nil
}
