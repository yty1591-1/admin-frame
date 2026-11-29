package domain_test

import (
	"errors"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// TestNewUploadTicketHappyPath 构造期必须把状态置为 pending、时间置为 UTC。
func TestNewUploadTicketHappyPath(t *testing.T) {
	now := fixedTime()
	ticket := mustTicket(t, now)
	if ticket.Status != domain.TicketPending {
		t.Fatalf("status = %s", ticket.Status)
	}
	if ticket.Bucket != domain.DefaultBucket {
		t.Fatalf("bucket = %q", ticket.Bucket)
	}
	if !ticket.CreatedAt.Equal(now) || !ticket.UpdatedAt.Equal(now) {
		t.Fatal("timestamps must be UTC now")
	}
	if !ticket.ExpiresAt.Equal(now.Add(ticketTTL)) {
		t.Fatalf("expires at = %s", ticket.ExpiresAt)
	}
}

// TestNewUploadTicketRequiresIdentity 标识字段缺一不可。
func TestNewUploadTicketRequiresIdentity(t *testing.T) {
	now := fixedTime()
	base := domain.UploadTicket{
		ID:           1,
		TicketID:     "01J8ZK4M2QX3N7P5RS9TVW6YB8",
		FileID:       "01J8ZK4M2QX3N7P5RS9TVW6YB9",
		TenantID:     "t_01HQ",
		OwnerID:      "u_1",
		ObjectKey:    "avatar/t_01HQ/2026/11/01J8ZK4M2QX3N7P5RS9TVW6YB9.png",
		Filename:     "头像.png",
		Category:     domain.CategoryAvatar,
		DeclaredSize: 1024,
		Mode:         domain.ModeSingle,
		ExpiresAt:    now.Add(ticketTTL),
	}
	cases := []struct {
		name   string
		mutate func(*domain.UploadTicket)
		want   error
	}{
		{"nil ticket id", func(t *domain.UploadTicket) { t.TicketID = " " }, domain.ErrInvalidArgument},
		{"nil file id", func(t *domain.UploadTicket) { t.FileID = "" }, domain.ErrInvalidArgument},
		{"nil tenant", func(t *domain.UploadTicket) { t.TenantID = "" }, domain.ErrInvalidArgument},
		{"nil owner", func(t *domain.UploadTicket) { t.OwnerID = "" }, domain.ErrInvalidArgument},
		{"unknown category", func(t *domain.UploadTicket) { t.Category = domain.Category("video") }, domain.ErrInvalidArgument},
		{"key tenant mismatch", func(t *domain.UploadTicket) { t.TenantID = "t_other" }, domain.ErrInvalidArgument},
		{"unknown mode", func(t *domain.UploadTicket) { t.Mode = domain.Mode("chunked") }, domain.ErrInvalidArgument},
		{"no expiry", func(t *domain.UploadTicket) { t.ExpiresAt = time.Time{} }, domain.ErrInvalidArgument},
	}
	for _, tc := range cases {
		in := base
		tc.mutate(&in)
		if _, err := domain.NewUploadTicket(in, now); !errors.Is(err, tc.want) {
			t.Fatalf("%s: got %v, want %v", tc.name, err, tc.want)
		}
	}
}

// TestTicketValidate 读取后复核票据自洽性。
func TestTicketValidate(t *testing.T) {
	now := fixedTime()
	ticket := mustTicket(t, now)
	if err := ticket.Validate(); err != nil {
		t.Fatalf("valid ticket: %v", err)
	}
	cases := []struct {
		name   string
		mutate func(*domain.UploadTicket)
	}{
		{"no id", func(t *domain.UploadTicket) { t.ID = 0 }},
		{"no ticket id", func(t *domain.UploadTicket) { t.TicketID = "" }},
		{"no file id", func(t *domain.UploadTicket) { t.FileID = "" }},
		{"no tenant", func(t *domain.UploadTicket) { t.TenantID = "" }},
		{"no owner", func(t *domain.UploadTicket) { t.OwnerID = "" }},
		{"bad category", func(t *domain.UploadTicket) { t.Category = domain.Category("video") }},
		{"bad mode", func(t *domain.UploadTicket) { t.Mode = domain.Mode("chunked") }},
		{"bad status", func(t *domain.UploadTicket) { t.Status = "cancelled" }},
		{"bad key", func(t *domain.UploadTicket) { t.ObjectKey = "avatar/t_other/2026/11/x.png" }},
		{"no expiry", func(t *domain.UploadTicket) { t.ExpiresAt = time.Time{} }},
	}
	for _, tc := range cases {
		broken := ticket
		tc.mutate(&broken)
		if err := broken.Validate(); !errors.Is(err, domain.ErrInvalidArgument) {
			t.Fatalf("%s: got %v", tc.name, err)
		}
	}
}

// TestTicketExpiredBoundary 到期时刻本身即视为过期（含边界）。
func TestTicketExpiredBoundary(t *testing.T) {
	now := fixedTime()
	ticket := mustTicket(t, now)
	if ticket.Expired(now) {
		t.Fatal("fresh ticket must not be expired")
	}
	if !ticket.Expired(now.Add(ticketTTL)) {
		t.Fatal("ticket must expire exactly at expires_at")
	}
	if !ticket.Expired(now.Add(ticketTTL + time.Second)) {
		t.Fatal("ticket must stay expired")
	}
	// 零值到期时间不算过期（由 Validate 单独拦截）。
	zero := ticket
	zero.ExpiresAt = time.Time{}
	if zero.Expired(now) {
		t.Fatal("zero expiry must not be treated as expired")
	}
}

// TestTicketCompleteMovesToCompleted 重复 complete 必须冲突（幂等由 app 层做）。
func TestTicketCompleteMovesToCompleted(t *testing.T) {
	now := fixedTime()
	ticket := mustTicket(t, now)
	later := now.Add(time.Minute)
	if err := ticket.Complete(later); err != nil {
		t.Fatalf("complete: %v", err)
	}
	if ticket.Status != domain.TicketCompleted {
		t.Fatalf("status = %s", ticket.Status)
	}
	if !ticket.UpdatedAt.Equal(later) {
		t.Fatalf("updated at = %s", ticket.UpdatedAt)
	}
	if err := ticket.Complete(later); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("double complete must conflict, got %v", err)
	}
	var nilTicket *domain.UploadTicket
	if err := nilTicket.Complete(later); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("nil ticket must be rejected, got %v", err)
	}
}

// TestTicketAbortAndExpire 两个终态互相独立且都不可再迁移。
func TestTicketAbortAndExpire(t *testing.T) {
	now := fixedTime()

	aborted := mustTicket(t, now)
	if err := aborted.Abort(now); err != nil {
		t.Fatalf("abort: %v", err)
	}
	if aborted.Status != domain.TicketAborted {
		t.Fatalf("status = %s", aborted.Status)
	}
	if err := aborted.Expire(now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("aborted must be terminal, got %v", err)
	}
	if err := aborted.Complete(now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("aborted must not complete, got %v", err)
	}

	expired := mustTicket(t, now)
	if err := expired.Expire(now); err != nil {
		t.Fatalf("expire: %v", err)
	}
	if expired.Status != domain.TicketExpired {
		t.Fatalf("status = %s", expired.Status)
	}
	if err := expired.Abort(now); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("expired must be terminal, got %v", err)
	}

	var nilTicket *domain.UploadTicket
	if err := nilTicket.Abort(now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("nil ticket must be rejected, got %v", err)
	}
	if err := nilTicket.Expire(now); !errors.Is(err, domain.ErrInvalidArgument) {
		t.Fatalf("nil ticket must be rejected, got %v", err)
	}
}

// TestTicketTransitionToRejectsIllegal 未登记迁移必须 ErrConflict。
func TestTicketTransitionToRejectsIllegal(t *testing.T) {
	if _, err := domain.TicketPending.TransitionTo(domain.TicketPending); !errors.Is(err, domain.ErrConflict) {
		t.Fatalf("self transition must conflict, got %v", err)
	}
	if got, err := domain.TicketPending.TransitionTo(domain.TicketCompleted); err != nil || got != domain.TicketCompleted {
		t.Fatalf("legal transition failed: %s, %v", got, err)
	}
	if !domain.TicketCompleted.Valid() || !domain.TicketAborted.Valid() || !domain.TicketExpired.Valid() {
		t.Fatal("terminal statuses must be valid")
	}
	if domain.TicketStatus("cancelled").Valid() {
		t.Fatal("unknown ticket status must be invalid")
	}
	if got := domain.TicketPending.String(); got != "pending" {
		t.Fatalf("String() = %q", got)
	}
}
