package persistence

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// ticketColumns 是 file_upload_ticket 的列清单（顺序与 scanTicket 严格对应）。
// file_id 预生成对象标识，complete 时写入 file_object；缺列会导致 Validate 失败。
const ticketColumns = `id, ticket_id, file_id, tenant_id, owner_id, bucket, object_key, filename,
	content_type, category, declared_size, mode, upload_id, part_count, status,
	expires_at, created_at, updated_at`

// TicketRepository 落 file_upload_ticket 表。
type TicketRepository struct {
	db *sql.DB
}

// NewTicketRepository 构造；空句柄拒绝。
func NewTicketRepository(sqlDB *sql.DB) (*TicketRepository, error) {
	if sqlDB == nil {
		return nil, errors.New("filestore ticket repository requires a database handle")
	}
	return &TicketRepository{db: sqlDB}, nil
}

// Create 实现 domain.TicketRepository。
func (r *TicketRepository) Create(ctx context.Context, ticket domain.UploadTicket) error {
	if err := ticket.Validate(); err != nil {
		return err
	}
	_, err := execScope(ctx, r.db).ExecContext(ctx,
		`INSERT INTO file_upload_ticket (`+ticketColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ticket.ID, ticket.TicketID, ticket.FileID, ticket.TenantID, ticket.OwnerID, ticket.Bucket,
		ticket.ObjectKey, ticket.Filename, ticket.ContentType, string(ticket.Category),
		ticket.DeclaredSize, string(ticket.Mode), nullString(ticket.UploadID),
		nullInt(ticket.PartCount), string(ticket.Status), ticket.ExpiresAt.UTC(),
		ticket.CreatedAt.UTC(), ticket.UpdatedAt.UTC())
	if err != nil {
		if isDuplicateEntry(err) {
			return domain.ErrConflict
		}
		return fmt.Errorf("filestore: insert ticket %s: %w", ticket.TicketID, err)
	}
	return nil
}

// GetByTicketID 实现 domain.TicketRepository：租户不符返回 ErrNotFound。
func (r *TicketRepository) GetByTicketID(ctx context.Context, tenantID, ticketID string) (domain.UploadTicket, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return domain.UploadTicket{}, domain.ErrNotFound
	}
	row := queryScope(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+ticketColumns+` FROM file_upload_ticket WHERE ticket_id = ? AND tenant_id = ?`,
		strings.TrimSpace(ticketID), tenant)
	ticket, err := scanTicket(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return domain.UploadTicket{}, domain.ErrNotFound
		}
		return domain.UploadTicket{}, fmt.Errorf("filestore: get ticket %s: %w", ticketID, err)
	}
	return ticket, nil
}

// Update 实现 domain.TicketRepository。
func (r *TicketRepository) Update(ctx context.Context, ticket domain.UploadTicket) error {
	if err := ticket.Validate(); err != nil {
		return err
	}
	res, err := execScope(ctx, r.db).ExecContext(ctx,
		`UPDATE file_upload_ticket
		    SET status = ?, upload_id = ?, part_count = ?, expires_at = ?, updated_at = ?
		  WHERE ticket_id = ? AND tenant_id = ?`,
		string(ticket.Status), nullString(ticket.UploadID), nullInt(ticket.PartCount),
		ticket.ExpiresAt.UTC(), ticket.UpdatedAt.UTC(), ticket.TicketID, ticket.TenantID)
	if err != nil {
		return fmt.Errorf("filestore: update ticket %s: %w", ticket.TicketID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("filestore: update ticket %s affected: %w", ticket.TicketID, err)
	}
	if affected == 0 {
		// 同值更新也返回 0：再确认行是否存在，避免把幂等写误判为不存在。
		var one int
		probe := queryScope(ctx, r.db).QueryRowContext(ctx,
			`SELECT 1 FROM file_upload_ticket WHERE ticket_id = ? AND tenant_id = ?`,
			ticket.TicketID, ticket.TenantID).Scan(&one)
		if errors.Is(probe, sql.ErrNoRows) {
			return domain.ErrNotFound
		}
		if probe != nil {
			return fmt.Errorf("filestore: probe ticket %s: %w", ticket.TicketID, probe)
		}
	}
	return nil
}

// ListExpired 实现 domain.TicketRepository：pending 且 expires_at < now。
func (r *TicketRepository) ListExpired(ctx context.Context, now time.Time, limit int) ([]domain.UploadTicket, error) {
	if limit <= 0 {
		return []domain.UploadTicket{}, nil
	}
	rows, err := queryScope(ctx, r.db).QueryContext(ctx,
		`SELECT `+ticketColumns+` FROM file_upload_ticket
		  WHERE status = ? AND expires_at < ?
		  ORDER BY expires_at ASC LIMIT ?`,
		string(domain.TicketPending), now.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("filestore: list expired tickets: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.UploadTicket, 0, limit)
	for rows.Next() {
		ticket, serr := scanTicket(rows)
		if serr != nil {
			return nil, fmt.Errorf("filestore: scan ticket: %w", serr)
		}
		out = append(out, ticket)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("filestore: iterate expired tickets: %w", err)
	}
	return out, nil
}

// CountPending 实现 domain.TicketRepository（指标 filestore_pending_tickets）。
func (r *TicketRepository) CountPending(ctx context.Context) (int64, error) {
	var count int64
	if err := queryScope(ctx, r.db).QueryRowContext(ctx,
		`SELECT COUNT(*) FROM file_upload_ticket WHERE status = ?`,
		string(domain.TicketPending)).Scan(&count); err != nil {
		return 0, fmt.Errorf("filestore: count pending tickets: %w", err)
	}
	return count, nil
}

// scanTicket 把一行扫描成 UploadTicket 并复核自洽性。
func scanTicket(s scanner) (domain.UploadTicket, error) {
	var ticket domain.UploadTicket
	var category, mode, status string
	var uploadID sql.NullString
	var partCount sql.NullInt64
	if err := s.Scan(&ticket.ID, &ticket.TicketID, &ticket.FileID, &ticket.TenantID, &ticket.OwnerID,
		&ticket.Bucket, &ticket.ObjectKey, &ticket.Filename, &ticket.ContentType,
		&category, &ticket.DeclaredSize, &mode, &uploadID, &partCount, &status,
		&ticket.ExpiresAt, &ticket.CreatedAt, &ticket.UpdatedAt); err != nil {
		return domain.UploadTicket{}, err
	}
	ticket.Category = domain.Category(category)
	ticket.Mode = domain.Mode(mode)
	ticket.Status = domain.TicketStatus(status)
	if uploadID.Valid {
		ticket.UploadID = uploadID.String
	}
	if partCount.Valid {
		ticket.PartCount = int(partCount.Int64)
	}
	if err := ticket.Validate(); err != nil {
		return domain.UploadTicket{}, err
	}
	return ticket, nil
}

// nullString 把空串转为 NULL（upload_id 仅 multipart 有值）。
func nullString(value string) any {
	if strings.TrimSpace(value) == "" {
		return nil
	}
	return value
}

// nullInt 把 0 转为 NULL（part_count 仅 multipart 有值）。
func nullInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}
