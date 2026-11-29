package memory

import (
	"context"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// TicketRepository 是直传票据的内存仓储。
type TicketRepository struct {
	mu      sync.RWMutex
	byID    map[int64]domain.UploadTicket
	byTick  map[string]int64
	nextID  int64
}

// NewTicketRepository 构造空仓储。
func NewTicketRepository() *TicketRepository {
	return &TicketRepository{byID: make(map[int64]domain.UploadTicket), byTick: make(map[string]int64)}
}

// Create 实现 domain.TicketRepository。
func (r *TicketRepository) Create(ctx context.Context, ticket domain.UploadTicket) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ticket.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.byTick[ticket.TicketID]; exists {
		return domain.ErrConflict
	}
	id := ticket.ID
	if id <= 0 {
		r.nextID++
		id = r.nextID
		ticket.ID = id
	}
	r.byID[id] = ticket
	r.byTick[ticket.TicketID] = id
	return nil
}

// GetByTicketID 实现 domain.TicketRepository：租户不符返回 ErrNotFound。
func (r *TicketRepository) GetByTicketID(ctx context.Context, tenantID, ticketID string) (domain.UploadTicket, error) {
	if err := ctx.Err(); err != nil {
		return domain.UploadTicket{}, err
	}
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.UploadTicket{}, domain.ErrNotFound
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, exists := r.byTick[strings.TrimSpace(ticketID)]
	if !exists {
		return domain.UploadTicket{}, domain.ErrNotFound
	}
	ticket := r.byID[id]
	if ticket.TenantID != tenant {
		return domain.UploadTicket{}, domain.ErrNotFound
	}
	return ticket, nil
}

// Update 实现 domain.TicketRepository。
func (r *TicketRepository) Update(ctx context.Context, ticket domain.UploadTicket) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := ticket.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	id, exists := r.byTick[ticket.TicketID]
	if !exists {
		return domain.ErrNotFound
	}
	if current := r.byID[id]; current.TenantID != ticket.TenantID {
		return domain.ErrNotFound
	}
	r.byID[id] = ticket
	return nil
}

// ListExpired 实现 domain.TicketRepository：pending 且已过期。
func (r *TicketRepository) ListExpired(ctx context.Context, now time.Time, limit int) ([]domain.UploadTicket, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	utc := now.UTC()
	r.mu.RLock()
	defer r.mu.RUnlock()
	ids := make([]int64, 0, len(r.byID))
	for id, ticket := range r.byID {
		if ticket.Status != domain.TicketPending {
			continue
		}
		if ticket.ExpiresAt.IsZero() || utc.Before(ticket.ExpiresAt) {
			continue
		}
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	out := make([]domain.UploadTicket, 0, len(ids))
	for _, id := range ids {
		if limit > 0 && len(out) >= limit {
			break
		}
		out = append(out, r.byID[id])
	}
	return out, nil
}

// CountPending 实现 domain.TicketRepository。
func (r *TicketRepository) CountPending(ctx context.Context) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	var count int64
	for _, ticket := range r.byID {
		if ticket.Status == domain.TicketPending {
			count++
		}
	}
	return count, nil
}
