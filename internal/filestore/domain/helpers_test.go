package domain_test

import (
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// ticketTTL 是测试用票据有效期（生产为分钟级）。
const ticketTTL = 15 * time.Minute

// fixedTime 返回固定时钟，避免测试依赖真实时间。
func fixedTime() time.Time {
	return time.Date(2026, time.November, 29, 3, 0, 0, 0, time.UTC)
}

// validSHA256 是 64 位小写十六进制摘要。
const validSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

// mustTicket 构造一张合法的单次上传票据。
func mustTicket(t *testing.T, now time.Time) domain.UploadTicket {
	t.Helper()
	ticket, err := domain.NewUploadTicket(domain.UploadTicket{
		ID:           1,
		TicketID:     "01J8ZK4M2QX3N7P5RS9TVW6YB8",
		FileID:       "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:     "t_01HQ",
		OwnerID:      "u_1",
		Bucket:       "default",
		ObjectKey:    "avatar/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.png",
		Filename:     "头像.png",
		Category:     domain.CategoryAvatar,
		DeclaredSize: 1024,
		Mode:         domain.ModeSingle,
		ExpiresAt:    now.Add(ticketTTL),
	}, now)
	if err != nil {
		t.Fatalf("mustTicket: %v", err)
	}
	return ticket
}

// mustObject 构造一个合法的 active 文件对象。
func mustObject(t *testing.T, now time.Time) domain.FileObject {
	t.Helper()
	object, err := domain.NewFileObject(domain.FileObject{
		ID:         2,
		FileID:     "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:   "t_01HQ",
		OwnerID:    "u_1",
		Bucket:     "default",
		ObjectKey:  "avatar/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.png",
		Filename:   "头像.png",
		SizeBytes:  1024,
		SHA256:     validSHA256,
		Category:   domain.CategoryAvatar,
		RefCount:   1,
	}, now)
	if err != nil {
		t.Fatalf("mustObject: %v", err)
	}
	return object
}
