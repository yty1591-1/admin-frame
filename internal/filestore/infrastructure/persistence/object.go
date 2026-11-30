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

// objectColumns 是 file_object 的列清单（顺序与 scanObject 严格对应）。
const objectColumns = `id, file_id, tenant_id, owner_id, bucket, object_key, filename,
	content_type, size_bytes, sha256, category, status, ref_count,
	expires_at, deleted_at, created_at, updated_at`

// ObjectRepository 落 file_object 表。
type ObjectRepository struct {
	db *sql.DB
}

// NewObjectRepository 构造；空句柄拒绝（与 tenant / robotgateway 口径一致）。
func NewObjectRepository(sqlDB *sql.DB) (*ObjectRepository, error) {
	if sqlDB == nil {
		return nil, errors.New("filestore object repository requires a database handle")
	}
	return &ObjectRepository{db: sqlDB}, nil
}

// Create 实现 domain.ObjectRepository。
func (r *ObjectRepository) Create(ctx context.Context, object domain.FileObject) error {
	if err := object.Validate(); err != nil {
		return err
	}
	_, err := execScope(ctx, r.db).ExecContext(ctx,
		`INSERT INTO file_object (`+objectColumns+`)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		object.ID, object.FileID, object.TenantID, object.OwnerID, object.Bucket,
		object.ObjectKey, object.Filename, object.ContentType, object.SizeBytes,
		object.SHA256, string(object.Category), string(object.Status), object.RefCount,
		nullTimeArg(object.ExpiresAt), nullTimeArg(object.DeletedAt),
		object.CreatedAt.UTC(), object.UpdatedAt.UTC())
	if err != nil {
		if isDuplicateEntry(err) {
			return domain.ErrConflict
		}
		return fmt.Errorf("filestore: insert file object %s: %w", object.FileID, err)
	}
	return nil
}

// Update 实现 domain.ObjectRepository。
//
// WHERE 同时带 file_id 与 tenant_id：只按 file_id 更新会让「读到别人的行」
// 或「被篡改的 file_id」直接改掉他人数据。
func (r *ObjectRepository) Update(ctx context.Context, object domain.FileObject) error {
	if err := object.Validate(); err != nil {
		return err
	}
	res, err := execScope(ctx, r.db).ExecContext(ctx,
		`UPDATE file_object
		    SET bucket = ?, object_key = ?, filename = ?, content_type = ?,
		        size_bytes = ?, sha256 = ?, category = ?, status = ?, ref_count = ?,
		        expires_at = ?, deleted_at = ?, updated_at = ?
		  WHERE file_id = ? AND tenant_id = ?`,
		object.Bucket, object.ObjectKey, object.Filename, object.ContentType,
		object.SizeBytes, object.SHA256, string(object.Category), string(object.Status),
		object.RefCount, nullTimeArg(object.ExpiresAt), nullTimeArg(object.DeletedAt),
		object.UpdatedAt.UTC(), object.FileID, object.TenantID)
	if err != nil {
		if isDuplicateEntry(err) {
			return domain.ErrConflict
		}
		return fmt.Errorf("filestore: update file object %s: %w", object.FileID, err)
	}
	affected, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("filestore: update file object %s affected: %w", object.FileID, err)
	}
	if affected == 0 {
		// 幂等更新（同值）时 MySQL 也返回 0，因此再确认一次行存在。
		exists, cerr := r.exists(ctx, object.TenantID, object.FileID)
		if cerr != nil {
			return cerr
		}
		if !exists {
			return domain.ErrNotFound
		}
	}
	return nil
}

// exists 复核行是否存在（仅用于区分「同值更新」与「行不存在」）。
func (r *ObjectRepository) exists(ctx context.Context, tenantID, fileID string) (bool, error) {
	var one int
	err := queryScope(ctx, r.db).QueryRowContext(ctx,
		`SELECT 1 FROM file_object WHERE file_id = ? AND tenant_id = ?`,
		fileID, tenantID).Scan(&one)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("filestore: probe file object %s: %w", fileID, err)
	}
	return true, nil
}

// GetByFileID 实现 domain.ObjectRepository。
func (r *ObjectRepository) GetByFileID(ctx context.Context, tenantID, fileID string) (domain.FileObject, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		// fail closed：空租户不得退化为无租户条件。
		return domain.FileObject{}, domain.ErrNotFound
	}
	row := queryScope(ctx, r.db).QueryRowContext(ctx,
		`SELECT `+objectColumns+` FROM file_object WHERE file_id = ? AND tenant_id = ?`,
		strings.TrimSpace(fileID), tenant)
	object, err := scanObject(row)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			// 不存在与跨租户共用同一哨兵（对外 40400）。
			return domain.FileObject{}, domain.ErrNotFound
		}
		return domain.FileObject{}, fmt.Errorf("filestore: get file object %s: %w", fileID, err)
	}
	return object, nil
}

// List 实现 domain.ObjectRepository。
func (r *ObjectRepository) List(ctx context.Context, filter domain.ObjectFilter) (domain.ObjectPage, error) {
	tenant := strings.TrimSpace(filter.TenantID)
	if tenant == "" {
		return domain.ObjectPage{}, domain.ErrInvalidArgument
	}
	where := []string{"tenant_id = ?"}
	args := []any{tenant}
	if owner := strings.TrimSpace(filter.OwnerID); owner != "" {
		where = append(where, "owner_id = ?")
		args = append(args, owner)
	}
	if filter.Category != "" {
		where = append(where, "category = ?")
		args = append(args, string(filter.Category))
	}
	if filter.Status != "" {
		where = append(where, "status = ?")
		args = append(args, string(filter.Status))
	} else {
		// 默认只列 active：回收站必须显式指定 status=deleted。
		where = append(where, "status = ?")
		args = append(args, string(domain.StatusActive))
	}
	if keyword := strings.TrimSpace(filter.Keyword); keyword != "" {
		where = append(where, "filename LIKE ? ESCAPE '\\\\'")
		args = append(args, "%"+escapeLike(keyword)+"%")
	}
	clause := " WHERE " + strings.Join(where, " AND ")

	var total int
	if err := queryScope(ctx, r.db).QueryRowContext(ctx,
		`SELECT COUNT(*) FROM file_object`+clause, args...).Scan(&total); err != nil {
		return domain.ObjectPage{}, fmt.Errorf("filestore: count file objects: %w", err)
	}

	limit := filter.Limit
	if limit <= 0 {
		return domain.ObjectPage{Items: []domain.FileObject{}, Total: total}, nil
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	rows, err := queryScope(ctx, r.db).QueryContext(ctx,
		`SELECT `+objectColumns+` FROM file_object`+clause+
			` ORDER BY created_at DESC, file_id ASC LIMIT ? OFFSET ?`,
		append(args, limit, offset)...)
	if err != nil {
		return domain.ObjectPage{}, fmt.Errorf("filestore: list file objects: %w", err)
	}
	defer func() { _ = rows.Close() }()

	items := make([]domain.FileObject, 0, limit)
	for rows.Next() {
		object, serr := scanObject(rows)
		if serr != nil {
			return domain.ObjectPage{}, fmt.Errorf("filestore: scan file object: %w", serr)
		}
		items = append(items, object)
	}
	if err := rows.Err(); err != nil {
		return domain.ObjectPage{}, fmt.Errorf("filestore: iterate file objects: %w", err)
	}
	return domain.ObjectPage{Items: items, Total: total}, nil
}

// ListByTenant 实现 domain.ObjectRepository（租户级联处置）。
func (r *ObjectRepository) ListByTenant(ctx context.Context, tenantID string, afterID int64, limit int) ([]domain.FileObject, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return nil, domain.ErrInvalidArgument
	}
	if limit <= 0 {
		return []domain.FileObject{}, nil
	}
	rows, err := queryScope(ctx, r.db).QueryContext(ctx,
		`SELECT `+objectColumns+` FROM file_object
		  WHERE tenant_id = ? AND id > ?
		  ORDER BY id ASC LIMIT ?`, tenant, afterID, limit)
	if err != nil {
		return nil, fmt.Errorf("filestore: list objects of tenant %s: %w", tenant, err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.FileObject, 0, limit)
	for rows.Next() {
		object, serr := scanObject(rows)
		if serr != nil {
			return nil, fmt.Errorf("filestore: scan file object: %w", serr)
		}
		out = append(out, object)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("filestore: iterate tenant objects: %w", err)
	}
	return out, nil
}

// ListTrashExpired 实现 domain.ObjectRepository（sweep 用）。
func (r *ObjectRepository) ListTrashExpired(ctx context.Context, before time.Time, limit int) ([]domain.FileObject, error) {
	if limit <= 0 {
		return []domain.FileObject{}, nil
	}
	rows, err := queryScope(ctx, r.db).QueryContext(ctx,
		`SELECT `+objectColumns+` FROM file_object
		  WHERE status = ? AND expires_at IS NOT NULL AND expires_at < ?
		  ORDER BY expires_at ASC LIMIT ?`, string(domain.StatusDeleted), before.UTC(), limit)
	if err != nil {
		return nil, fmt.Errorf("filestore: list expired trash: %w", err)
	}
	defer func() { _ = rows.Close() }()
	out := make([]domain.FileObject, 0, limit)
	for rows.Next() {
		object, serr := scanObject(rows)
		if serr != nil {
			return nil, fmt.Errorf("filestore: scan trash object: %w", serr)
		}
		out = append(out, object)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("filestore: iterate trash objects: %w", err)
	}
	return out, nil
}

// CountByStatus 实现 domain.ObjectRepository（A 端 usage 报表）。
func (r *ObjectRepository) CountByStatus(ctx context.Context, tenantID string, status domain.Status) (int64, error) {
	tenant := strings.TrimSpace(tenantID)
	if tenant == "" {
		return 0, domain.ErrInvalidArgument
	}
	var count int64
	if err := queryScope(ctx, r.db).QueryRowContext(ctx,
		`SELECT COUNT(*) FROM file_object WHERE tenant_id = ? AND status = ?`,
		tenant, string(status)).Scan(&count); err != nil {
		return 0, fmt.Errorf("filestore: count objects by status: %w", err)
	}
	return count, nil
}

// scanner 抽象 *sql.Row 与 *sql.Rows 的 Scan。
type scanner interface{ Scan(dest ...any) error }

// scanObject 把一行扫描成 FileObject 并复核自洽性。
func scanObject(s scanner) (domain.FileObject, error) {
	var object domain.FileObject
	var category, status string
	var expiresAt, deletedAt sql.NullTime
	if err := s.Scan(&object.ID, &object.FileID, &object.TenantID, &object.OwnerID,
		&object.Bucket, &object.ObjectKey, &object.Filename, &object.ContentType,
		&object.SizeBytes, &object.SHA256, &category, &status, &object.RefCount,
		&expiresAt, &deletedAt, &object.CreatedAt, &object.UpdatedAt); err != nil {
		return domain.FileObject{}, err
	}
	object.Category = domain.Category(category)
	object.Status = domain.Status(status)
	object.ExpiresAt = timeFromNull(expiresAt)
	object.DeletedAt = timeFromNull(deletedAt)
	// 读取后复核：脏数据（被篡改的键 / 状态）不得被当作合法对象继续使用。
	if err := object.Validate(); err != nil {
		return domain.FileObject{}, err
	}
	return object, nil
}
