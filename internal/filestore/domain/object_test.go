package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// TestNewFileObjectDefaults 构造期必须补默认桶、MIME、引用计数。
func TestNewFileObjectDefaults(t *testing.T) {
	now := fixedTime()
	object, err := domain.NewFileObject(domain.FileObject{
		ID:        2,
		FileID:    "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:  "t_01HQ",
		OwnerID:   "u_1",
		ObjectKey: "avatar/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.png",
		Filename:  "../../头像.PNG",
		SizeBytes: 2048,
		SHA256:    strings.ToUpper(validSHA256),
		Category:  domain.CategoryAvatar,
	}, now)

	if err != nil {
		t.Fatalf("NewFileObject: %v", err)
	}
	if object.Bucket != domain.DefaultBucket {
		t.Fatalf("bucket = %q, want %q", object.Bucket, domain.DefaultBucket)
	}
	if object.ContentType != "image/png" {
		t.Fatalf("content type = %q", object.ContentType)
	}
	if object.RefCount != 1 {
		t.Fatalf("ref count = %d", object.RefCount)
	}
	if object.Status != domain.StatusActive {
		t.Fatalf("status = %s", object.Status)
	}
	if object.SHA256 != validSHA256 {
		t.Fatalf("sha256 must be lowercased, got %q", object.SHA256)
	}
	if object.Filename != "头像.PNG" {
		t.Fatalf("filename = %q", object.Filename)
	}
	if !object.CreatedAt.Equal(now) || !object.UpdatedAt.Equal(now) {
		t.Fatalf("timestamps must be UTC now")
	}
}

// TestNewFileObjectRejectsInvalidInput 构造期拒绝所有非法输入。
func TestNewFileObjectRejectsInvalidInput(t *testing.T) {
	now := fixedTime()
	base := domain.FileObject{
		ID:        2,
		FileID:    "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:  "t_01HQ",
		OwnerID:   "u_1",
		ObjectKey: "avatar/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.png",
		Filename:  "头像.png",
		SizeBytes: 2048,
		SHA256:    validSHA256,
		Category:  domain.CategoryAvatar,
	}
	cases := []struct {
		name   string
		mutate func(*domain.FileObject)
		want   error
	}{
		{"empty file id", func(o *domain.FileObject) { o.FileID = " " }, domain.ErrInvalidArgument},
		{"empty tenant", func(o *domain.FileObject) { o.TenantID = "" }, domain.ErrInvalidArgument},
		{"empty owner", func(o *domain.FileObject) { o.OwnerID = "" }, domain.ErrInvalidArgument},
		{"unknown category", func(o *domain.FileObject) { o.Category = domain.Category("video") }, domain.ErrInvalidArgument},
		{"key tenant mismatch", func(o *domain.FileObject) { o.TenantID = "t_other" }, domain.ErrInvalidArgument},
		{"zero size", func(o *domain.FileObject) { o.SizeBytes = 0 }, domain.ErrSizeRejected},
		{"short sha", func(o *domain.FileObject) { o.SHA256 = "abc" }, domain.ErrInvalidArgument},
		{"non hex sha", func(o *domain.FileObject) { o.SHA256 = strings.Repeat("g", 64) }, domain.ErrInvalidArgument},
	}
	for _, tc := range cases {
		in := base
		tc.mutate(&in)
		if _, err := domain.NewFileObject(in, now); !errors.Is(err, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
}

// TestFileObjectValidate 自洽性校验在读取后复核。
func TestFileObjectValidate(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if err := object.Validate(); err != nil {
		t.Fatalf("valid object: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*domain.FileObject)
	}{
		{"no id", func(o *domain.FileObject) { o.ID = 0 }},
		{"no file id", func(o *domain.FileObject) { o.FileID = "" }},
		{"no tenant", func(o *domain.FileObject) { o.TenantID = "" }},
		{"no owner", func(o *domain.FileObject) { o.OwnerID = "" }},
		{"no bucket", func(o *domain.FileObject) { o.Bucket = "" }},
		{"bad category", func(o *domain.FileObject) { o.Category = domain.Category("video") }},
		{"bad status", func(o *domain.FileObject) { o.Status = "archived" }},
		{"bad key", func(o *domain.FileObject) { o.ObjectKey = "avatar/t_other/2026/11/x.png" }},
		{"negative size", func(o *domain.FileObject) { o.SizeBytes = -1 }},
		{"zero ref count", func(o *domain.FileObject) { o.RefCount = 0 }},
		{"zero created", func(o *domain.FileObject) { o.CreatedAt = time.Time{} }},
		{"zero updated", func(o *domain.FileObject) { o.UpdatedAt = time.Time{} }},
	}
	for _, tc := range cases {
		broken := object
		tc.mutate(&broken)
		if err := broken.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Fatalf("%s: got %v", tc.name, err)
		}
	}
}

// TestFileObjectVisibility 可见性与租户隔离。
func TestFileObjectVisibility(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if !object.Visible() || !object.VisibleTo("t_01HQ") {
		t.Fatal("active object must be visible to its tenant")
	}
	if object.VisibleTo("t_other") {
		t.Fatal("cross tenant visibility must be denied")
	}
	deleted := object
	if err := deleted.SoftDelete(now, 30); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if !deleted.Visible() {
		t.Fatal("deleted object stays visible (trash listing)")
	}
	if err := deleted.Purge(now); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if deleted.Visible() {
		t.Fatal("purged object must be invisible")
	}
}

// TestEnsureDownloadableHidesReason 不可下载一律 ErrNotFound（不泄漏原因）。
func TestEnsureDownloadableHidesReason(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if err := object.EnsureDownloadable("t_01HQ"); err != nil {
		t.Fatalf("active object must be downloadable: %v", err)
	}
	if err := object.EnsureDownloadable("t_other"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross tenant must be ErrNotFound, got %v", err)
	}

	quarantined := object
	if err := quarantined.Quarantine(now); err != nil {
		t.Fatalf("quarantine: %v", err)
	}
	if err := quarantined.EnsureDownloadable("t_01HQ"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("quarantined must not be downloadable, got %v", err)
	}

	deleted := object
	if err := deleted.SoftDelete(now, 30); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if err := deleted.EnsureDownloadable("t_01HQ"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("deleted must not be downloadable, got %v", err)
	}
}

// TestSoftDeleteSetsRetentionWindow 回收站保留期按配置计算。
func TestSoftDeleteSetsRetentionWindow(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if err := object.SoftDelete(now, 30); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if object.Status != domain.StatusDeleted {
		t.Fatalf("status = %s", object.Status)
	}
	if !object.DeletedAt.Equal(now) {
		t.Fatalf("deleted at = %s", object.DeletedAt)
	}
	if want := now.AddDate(0, 0, 30); !object.ExpiresAt.Equal(want) {
		t.Fatalf("expires at = %s, want %s", object.ExpiresAt, want)
	}
}

// TestSoftDeleteZeroRetentionPurgesImmediately trash_retention_days=0 立即物理删。
func TestSoftDeleteZeroRetentionPurgesImmediately(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if err := object.SoftDelete(now, 0); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if object.Status != domain.StatusPurged {
		t.Fatalf("status = %s, want purged", object.Status)
	}
	if !object.ExpiresAt.IsZero() {
		t.Fatalf("purged object must not carry a retention deadline")
	}
}

// TestSoftDeleteRejectsIllegalSource 只有 active 能进回收站。
func TestSoftDeleteRejectsIllegalSource(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if err := object.SoftDelete(now, 30); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	// 二次软删非法。
	if err := object.SoftDelete(now, 30); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("double soft delete must conflict, got %v", err)
	}
	var nilObject *domain.FileObject
	if err := nilObject.SoftDelete(now, 30); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("nil object must be rejected, got %v", err)
	}
}

// TestRestoreFromTrash 恢复必须清空回收站字段。
func TestRestoreFromTrash(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if err := object.SoftDelete(now, 30); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	later := now.Add(time.Hour)
	if err := object.Restore(later); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if object.Status != domain.StatusActive {
		t.Fatalf("status = %s", object.Status)
	}
	if !object.DeletedAt.IsZero() || !object.ExpiresAt.IsZero() {
		t.Fatal("restore must clear trash timestamps")
	}
	if !object.UpdatedAt.Equal(later) {
		t.Fatalf("updated at = %s", object.UpdatedAt)
	}
	// 已恢复的对象再恢复非法。
	if err := object.Restore(later); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("double restore must conflict, got %v", err)
	}
	var nilObject *domain.FileObject
	if err := nilObject.Restore(later); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("nil object must be rejected, got %v", err)
	}
}

// TestPurgeOnlyFromTrash 未软删的对象不能直接物理删。
func TestPurgeOnlyFromTrash(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if err := object.Purge(now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("purge from active must conflict, got %v", err)
	}
	if err := object.SoftDelete(now, 30); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	if err := object.Purge(now); err != nil {
		t.Fatalf("purge: %v", err)
	}
	if object.Status != domain.StatusPurged {
		t.Fatalf("status = %s", object.Status)
	}
	var nilObject *domain.FileObject
	if err := nilObject.Purge(now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("nil object must be rejected, got %v", err)
	}
}

// TestQuarantineAndReject 隔离只能来自 active，拒绝只能来自 quarantined。
func TestQuarantineAndReject(t *testing.T) {
	now := fixedTime()
	object := mustObject(t, now)
	if err := object.MarkRejected(now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("reject from active must conflict, got %v", err)
	}
	if err := object.Quarantine(now); err != nil {
		t.Fatalf("quarantine: %v", err)
	}
	if object.Status != domain.StatusQuarantined {
		t.Fatalf("status = %s", object.Status)
	}
	if err := object.MarkRejected(now); err != nil {
		t.Fatalf("reject: %v", err)
	}
	if object.Status != domain.StatusRejected {
		t.Fatalf("status = %s", object.Status)
	}
	if !object.ExpiresAt.IsZero() {
		t.Fatal("rejected object must not carry a retention deadline")
	}
	// rejected 是终态。
	if err := object.Quarantine(now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("rejected must be terminal, got %v", err)
	}
	var nilObject *domain.FileObject
	if err := nilObject.Quarantine(now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("nil object must be rejected, got %v", err)
	}
	if err := nilObject.MarkRejected(now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("nil object must be rejected, got %v", err)
	}
}
