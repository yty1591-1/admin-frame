package domain_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// TestStatusMachineCoversAllLegalTransitions 守护 §3.2 状态机的合法迁移。
//
// 状态机是安全边界：非法迁移若被放行，rejected 对象能被恢复成可下载，
// 或 purged 对象重新出现。因此每条合法边都要有断言。
func TestStatusMachineCoversAllLegalTransitions(t *testing.T) {
	legal := map[domain.Status][]domain.Status{
		domain.StatusPending:     {domain.StatusActive, domain.StatusExpired},
		domain.StatusActive:      {domain.StatusDeleted, domain.StatusQuarantined},
		domain.StatusQuarantined: {domain.StatusActive, domain.StatusRejected},
		domain.StatusDeleted:     {domain.StatusActive, domain.StatusPurged},
		domain.StatusRejected:    {},
		domain.StatusExpired:     {},
		domain.StatusPurged:      {},
	}
	for from, targets := range legal {
		for _, to := range targets {
			if !from.CanTransitionTo(to) {
				t.Fatalf("%s -> %s must be legal", from, to)
			}
			got, err := from.TransitionTo(to)
			if err != nil || got != to {
				t.Fatalf("%s -> %s: got %s, %v", from, to, got, err)
			}
		}
		// 未登记的迁移一律非法（含自迁移）。
		for _, candidate := range domain.Statuses() {
			registered := false
			for _, to := range targets {
				if candidate == to {
					registered = true
					break
				}
			}
			if registered {
				continue
			}
			if from.CanTransitionTo(candidate) {
				t.Fatalf("%s -> %s must be rejected", from, candidate)
			}
			if _, err := from.TransitionTo(candidate); !errors.Is(err, domain.ErrConflict) {
				t.Fatalf("%s -> %s must return ErrConflict, got %v", from, candidate, err)
			}
		}
	}
}

// TestStatusTerminalIsAbsolute 终态不可再迁移。
func TestStatusTerminalIsAbsolute(t *testing.T) {
	for _, status := range []domain.Status{domain.StatusRejected, domain.StatusExpired, domain.StatusPurged} {
		if !status.Terminal() {
			t.Fatalf("%s must be terminal", status)
		}
		for _, next := range domain.Statuses() {
			if status.CanTransitionTo(next) {
				t.Fatalf("terminal %s must not move to %s", status, next)
			}
		}
	}
	if domain.StatusActive.Terminal() || domain.StatusDeleted.Terminal() {
		t.Fatal("active and deleted must not be terminal")
	}
}

// TestStatusDownloadableOnlyForActive 只有 active 可签发下载地址（决议 3）。
func TestStatusDownloadableOnlyForActive(t *testing.T) {
	for _, status := range domain.Statuses() {
		want := status == domain.StatusActive
		if got := status.Downloadable(); got != want {
			t.Fatalf("%s.Downloadable() = %v, want %v", status, got, want)
		}
	}
}

// TestStatusQuotaAccountingMatchesDocument 守护 §3.2 的「计入配额」列。
func TestStatusQuotaAccountingMatchesDocument(t *testing.T) {
	want := map[domain.Status]bool{
		domain.StatusPending:     true,
		domain.StatusActive:      true,
		domain.StatusQuarantined: true,
		domain.StatusDeleted:     true,
		domain.StatusRejected:    false,
		domain.StatusExpired:     false,
		domain.StatusPurged:      false,
	}
	for status, expected := range want {
		if got := status.CountsQuota(); got != expected {
			t.Fatalf("%s.CountsQuota() = %v, want %v", status, got, expected)
		}
	}
}

// TestParseStatusRejectsUnknown 未知状态必须拒绝（仓储读到脏数据时 fail closed）。
func TestParseStatusRejectsUnknown(t *testing.T) {
	if _, err := domain.ParseStatus("archived"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("unknown status must be rejected, got %v", err)
	}
	if got, err := domain.ParseStatus(" active "); err != nil || got != domain.StatusActive {
		t.Fatalf("ParseStatus(active) = %q, %v", got, err)
	}
}

// TestCategoryEnumIsClosed 类别是封闭枚举，大小写敏感。
func TestCategoryEnumIsClosed(t *testing.T) {
	for _, category := range domain.Categories() {
		if !category.Valid() {
			t.Fatalf("%s must be valid", category)
		}
		if _, err := domain.ParseCategory(category.String()); err != nil {
			t.Fatalf("ParseCategory(%s): %v", category, err)
		}
	}
	if _, err := domain.ParseCategory("Avatar"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatal("category matching must be case sensitive")
	}
	if _, err := domain.ParseCategory("video"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatal("unknown category must be rejected")
	}
}

// TestModeEnumIsClosed 传输路径是封闭枚举。
func TestModeEnumIsClosed(t *testing.T) {
	for _, mode := range domain.Modes() {
		if !mode.Valid() {
			t.Fatalf("%s must be valid", mode)
		}
	}
	if _, err := domain.ParseMode("chunked"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatal("unknown mode must be rejected")
	}
	if got, err := domain.ParseMode(" multipart "); err != nil || got != domain.ModeMultipart {
		t.Fatalf("ParseMode(multipart) = %q, %v", got, err)
	}
}

// TestTicketStatusMachine 票据状态机：三个终态，pending 之外不可迁移。
func TestTicketStatusMachine(t *testing.T) {
	legal := []domain.TicketStatus{
		domain.TicketCompleted, domain.TicketExpired, domain.TicketAborted,
	}
	for _, to := range legal {
		if !domain.TicketPending.CanTransitionTo(to) {
			t.Fatalf("pending -> %s must be legal", to)
		}
	}
	for _, terminal := range legal {
		for _, to := range []domain.TicketStatus{
			domain.TicketPending, domain.TicketCompleted, domain.TicketExpired, domain.TicketAborted,
		} {
			if terminal.CanTransitionTo(to) {
				t.Fatalf("terminal %s must not move to %s", terminal, to)
			}
		}
	}
	if _, err := domain.ParseTicketStatus("cancelled"); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatal("unknown ticket status must be rejected")
	}
}

// TestTicketUsableRequiresPendingAndUnexpired 过期但未 sweep 的票据也不可用。
func TestTicketUsableRequiresPendingAndUnexpired(t *testing.T) {
	now := fixedTime()
	ticket := mustTicket(t, now)

	if !ticket.Usable(now) {
		t.Fatal("fresh pending ticket must be usable")
	}
	if ticket.Usable(now.Add(2 * ticketTTL)) {
		t.Fatal("expired ticket must not be usable")
	}
	completed := ticket
	if err := completed.Complete(now); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if completed.Usable(now) {
		t.Fatal("completed ticket must not be usable")
	}
}

// TestTicketEnsureOwnedByHidesExistence 跨租户访问票据必须返回 ErrNotFound。
func TestTicketEnsureOwnedByHidesExistence(t *testing.T) {
	ticket := mustTicket(t, fixedTime())
	if err := ticket.EnsureOwnedBy("t_other"); !errors.Is(err, domain.ErrNotFound) {
		t.Fatalf("cross tenant ticket access must be ErrNotFound, got %v", err)
	}
	if err := ticket.EnsureOwnedBy(ticket.TenantID); err != nil {
		t.Fatalf("owner access must pass: %v", err)
	}
}

// TestNewUploadTicketValidatesMultipartFields 分片票据必须带 uploadID 与片数。
func TestNewUploadTicketValidatesMultipartFields(t *testing.T) {
	now := fixedTime()
	base := domain.UploadTicket{
		ID:           1,
		TicketID:     "01J8ZK4M2QX3N7P5RS9TVW6YB8",
		FileID:       "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:     "t_01HQ",
		OwnerID:      "u_1",
		Bucket:       "default",
		ObjectKey:    "contract/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.pdf",
		Filename:     "协议.pdf",
		Category:     domain.CategoryContract,
		DeclaredSize: 32 << 20,
		Mode:         domain.ModeMultipart,
		ExpiresAt:    now.Add(24 * time.Hour),
	}

	if _, err := domain.NewUploadTicket(base, now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("multipart ticket without upload id must be rejected, got %v", err)
	}
	base.UploadID = "2~abc"
	if _, err := domain.NewUploadTicket(base, now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("multipart ticket without part count must be rejected, got %v", err)
	}
	base.PartCount = 4
	if _, err := domain.NewUploadTicket(base, now); err != nil {
		t.Fatalf("valid multipart ticket: %v", err)
	}

	// single 模式不需要 uploadID / partCount。
	base.Mode = domain.ModeSingle
	base.UploadID = ""
	base.PartCount = 0
	if _, err := domain.NewUploadTicket(base, now); err != nil {
		t.Fatalf("valid single ticket: %v", err)
	}
}

// TestNewUploadTicketRequiresPositiveDeclaredSize 声明大小必须为正。
func TestNewUploadTicketRequiresPositiveDeclaredSize(t *testing.T) {
	now := fixedTime()
	base := domain.UploadTicket{
		ID:        1,
		TicketID:  "01J8ZK4M2QX3N7P5RS9TVW6YB8",
		FileID:    "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:  "t_01HQ",
		OwnerID:   "u_1",
		ObjectKey: "avatar/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.png",
		Filename:  "头像.png",
		Category:  domain.CategoryAvatar,
		Mode:      domain.ModeSingle,
		ExpiresAt: now.Add(15 * time.Minute),
	}
	if _, err := domain.NewUploadTicket(base, now); !errors.Is(err, domain.ErrSizeRejected) {
		t.Fatalf("zero declared size must be rejected, got %v", err)
	}
}

// TestNewUploadTicketSanitizesFilename 文件名消毒必须在构造期完成。
func TestNewUploadTicketSanitizesFilename(t *testing.T) {
	now := fixedTime()
	ticket, err := domain.NewUploadTicket(domain.UploadTicket{
		ID:           1,
		TicketID:     "01J8ZK4M2QX3N7P5RS9TVW6YB8",
		FileID:       "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:     "t_01HQ",
		OwnerID:      "u_1",
		ObjectKey:    "avatar/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.png",
		Filename:     "../../etc/头像\n.png",
		Category:     domain.CategoryAvatar,
		DeclaredSize: 1024,
		Mode:         domain.ModeSingle,
		ExpiresAt:    now.Add(15 * time.Minute),
	}, now)
	if err != nil {
		t.Fatalf("new ticket: %v", err)
	}
	if strings.ContainsAny(ticket.Filename, "/\\\n") {
		t.Fatalf("filename must be sanitized, got %q", ticket.Filename)
	}
	if ticket.Filename != "头像.png" {
		t.Fatalf("filename = %q, want 头像.png", ticket.Filename)
	}
}
