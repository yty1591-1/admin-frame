package app_test

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/app"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

// newUploadService 用 fixture 构造上传用例。
func (f *fixture) newUploadService(t *testing.T) *app.UploadService {
	t.Helper()
	svc, err := app.NewUploadService(app.UploadDependencies{
		Objects: f.objects,
		Tickets: f.tickets,
		Usage:   f.usage,
		Blobs:   f.blobs,
		Quota:   f.quota,
		Clock:   f.clock,
		Audit:   f.events,
		IDs:     f.ids,
		Metrics: f.metrics,
	}, app.UploadOptions{Config: f.cfg, Bucket: f.bucket, Service: f.service})
	if err != nil {
		t.Fatalf("new upload service: %v", err)
	}
	return svc
}

// newDownloadService 用 fixture 构造下载用例。
func (f *fixture) newDownloadService(t *testing.T) *app.DownloadService {
	t.Helper()
	svc, err := app.NewDownloadService(app.DownloadDependencies{
		Objects: f.objects,
		Blobs:   f.blobs,
		Clock:   f.clock,
		Audit:   f.events,
		IDs:     f.ids,
		Metrics: f.metrics,
	}, app.UploadOptions{Config: f.cfg, Bucket: f.bucket, Service: f.service})
	if err != nil {
		t.Fatalf("new download service: %v", err)
	}
	return svc
}

// newObjectService 用 fixture 构造对象治理用例。
func (f *fixture) newObjectService(t *testing.T) *app.ObjectService {
	t.Helper()
	svc, err := app.NewObjectService(app.ObjectDependencies{
		Objects: f.objects,
		Usage:   f.usage,
		Blobs:   f.blobs,
		Clock:   f.clock,
		Audit:   f.events,
		IDs:     f.ids,
	}, app.UploadOptions{Config: f.cfg, Bucket: f.bucket, Service: f.service})
	if err != nil {
		t.Fatalf("new object service: %v", err)
	}
	return svc
}

// bizPrincipal 返回一个 B 端商户主体。
func bizPrincipal(tenant, owner string) app.Principal {
	return app.Principal{TenantID: tenant, OwnerID: owner, Channel: "biz", TraceID: "trace-biz"}
}

// adminPrincipal 返回一个 A 端运营主体。
func adminPrincipal(tenant, owner string) app.Principal {
	return app.Principal{TenantID: tenant, OwnerID: owner, Channel: "admin", TraceID: "trace-admin"}
}

// uploadSingleFile 走完一次完整的单次直传（签票 → 直传 → complete）。
//
// body 必须与扩展名匹配的魔数一起传（avatar/attachment 为通用二进制，
// 用 attachment 类别 + 已登记扩展名（.pdf），并给出对应魔数样本。
//
//nolint:gocritic // unnamedResult: 调用点按 (fileID, ticketID) 位置解构
func (f *fixture) uploadSingleFile(t *testing.T, svc *app.UploadService, p app.Principal, filename string, body []byte) (string, string) {
	t.Helper()
	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category:  "attachment",
		Filename:  filename,
		SizeBytes: int64(len(body)),
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	if ticket.Form == nil {
		t.Fatalf("single mode must return a POST policy form")
	}
	key := ticket.Form.Fields["key"]
	f.blobs.put(key, body)
	object, err := svc.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticket.TicketID})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	return object.FileID, key
}

// TestUploadCompleteRecordsMetrics 固化 FS-R03：complete 成功必须打 Upload/UploadBytes。
func TestUploadCompleteRecordsMetrics(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")
	// %PDF 魔数样本，满足 attachment/.pdf 校验。
	body := append([]byte("%PDF-1.4"), bytes.Repeat([]byte("x"), 64)...)
	_, _ = f.uploadSingleFile(t, svc, p, "doc.pdf", body)
	hits := f.metrics.uploadHits()
	found := false
	for _, hit := range hits {
		if hit == "ok/attachment" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("upload metrics = %v, want ok/attachment", hits)
	}
	if f.metrics.bytes != int64(len(body)) {
		t.Fatalf("upload bytes = %d, want %d", f.metrics.bytes, len(body))
	}
}

// TestCreateTicketSingleMode 覆盖单次路径的完整签票结果。
func TestCreateTicketSingleMode(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	result, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category:  "avatar",
		Filename:  "头像.png",
		SizeBytes: 1024,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	if result.Mode != "single" {
		t.Fatalf("mode = %s, want single", result.Mode)
	}
	if len(result.FileID) != 26 {
		t.Fatalf("file id = %q, want 26-char ULID", result.FileID)
	}
	// 对象键必须含租户前缀与年份月份，且不含原始文件名。
	key := result.Form.Fields["key"]
	wantPrefix := "avatar/t_acme/" + f.clock.Now().Format("2006/01") + "/"
	if !strings.HasPrefix(key, wantPrefix) {
		t.Fatalf("object key = %q, want prefix %q", key, wantPrefix)
	}
	if strings.Contains(key, "头像") {
		t.Fatalf("object key must not contain the original filename: %q", key)
	}
	if !strings.HasSuffix(key, ".png") {
		t.Fatalf("object key = %q, want .png suffix", key)
	}
	// content-length-range 的上下界必须来自声明大小与全局上限。
	if got := result.Form.Fields["x-fake-min-bytes"]; got != "1024" {
		t.Fatalf("min bytes = %s, want 1024", got)
	}
	if got := result.Form.Fields["x-fake-max-bytes"]; got != "65536" {
		t.Fatalf("max bytes = %s, want 65536", got)
	}
	// 预占已发生。
	usage, err := f.usage.Get(context.Background(), "t_acme")
	if err != nil {
		t.Fatalf("get usage: %v", err)
	}
	if usage.UsedBytes != 1024 {
		t.Fatalf("reserved bytes = %d, want 1024", usage.UsedBytes)
	}
}

// TestCreateTicketRejectsLateExtension 覆盖扩展名 / 类别不匹配的拒绝。
func TestCreateTicketRejectsLateExtension(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	_, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "avatar", Filename: "evil.exe", SizeBytes: 100,
	})
	if err == nil {
		t.Fatal("want rejection for .exe under avatar")
	}
	var appErr *apperr.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeBadRequest {
		t.Fatalf("error = %v, want 40000", err)
	}
	// 拒绝后不得留下预占。
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 0 {
		t.Fatalf("reserved = %d after rejection, want 0", usage.UsedBytes)
	}
	// 拒绝要留审计。
	if _, ok := f.events.find("file.upload_rejected"); !ok {
		t.Fatalf("file.upload_rejected audit missing, got %v", f.events.actions())
	}
}

// TestCreateTicketRejectsOversize 覆盖超过全局上限的拒绝。
func TestCreateTicketRejectsOversize(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	_, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "big.pdf", SizeBytes: f.cfg.MaxFileBytes + 1,
	})
	if err == nil {
		t.Fatal("want rejection for oversize file")
	}
	var appErr *apperr.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeBadRequest {
		t.Fatalf("error = %v, want 40000", err)
	}
}

// TestFilestoreQuotaExceeded 是必备越权 / 限额用例（FS-05 点名）。
//
// 同时校验三件事：超限 42900、不得签出票据、不得留下预占。
func TestFilestoreQuotaExceeded(t *testing.T) {
	f := newFixture(t)
	f.quota = &fakeQuota{limit: 2048}
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	if _, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "a.pdf", SizeBytes: 1536,
	}); err != nil {
		t.Fatalf("first ticket (within quota): %v", err)
	}

	_, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "b.pdf", SizeBytes: 1024,
	})
	if err == nil {
		t.Fatal("want quota rejection")
	}
	var appErr *apperr.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeTooManyRequests {
		t.Fatalf("error = %v, want 42900", err)
	}
	// 超限的 1024 必须回滚：用量停在第一次的 1536。
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 1536 {
		t.Fatalf("used = %d after quota rejection, want 1536", usage.UsedBytes)
	}
	if _, ok := f.events.find("file.quota_rejected"); !ok {
		t.Fatalf("file.quota_rejected audit missing, got %v", f.events.actions())
	}
}

// TestQuotaNotEnforcedStillCounts 覆盖 quota_enforced=false 的灰度语义：只统计不拒绝。
func TestQuotaNotEnforcedStillCounts(t *testing.T) {
	f := newFixture(t)
	f.cfg.QuotaEnforced = ptr(false)
	f.quota = &fakeQuota{limit: 100}
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	if _, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "a.pdf", SizeBytes: 1000,
	}); err != nil {
		t.Fatalf("create ticket with enforcement off: %v", err)
	}
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 1000 {
		t.Fatalf("usage = %d, want 1000 (still counted)", usage.UsedBytes)
	}
}

// TestFilestoreCrossTenantDenied 是必备越权用例（FS-05 点名）。
//
// 商户 A 的 file_id 对商户 B 必须表现为「不存在」，而不是 40300：
// 403 会确认该 ID 真实存在，等于给枚举攻击提供 oracle。
func TestFilestoreCrossTenantDenied(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	down := f.newDownloadService(t)

	ownerA := bizPrincipal("t_acme", "u_1001")
	fileID, _ := f.uploadSingleFile(t, svc, ownerA, "contract-a.pdf", []byte("%PDF-1.7 test body"))

	intruder := bizPrincipal("t_globex", "u_2001")
	if _, err := down.Get(context.Background(), intruder, fileID); err == nil {
		t.Fatal("cross-tenant read must fail")
	} else {
		var appErr *apperr.AppError
		if !errors.As(err, &appErr) || appErr.Code != apperr.CodeNotFound {
			t.Fatalf("error = %v, want 40400 (not 40300)", err)
		}
	}
	if _, err := down.OpenURL(context.Background(), intruder, fileID); err == nil {
		t.Fatal("cross-tenant presign must fail")
	}
	// 也不得能删、能恢复。
	objects := f.newObjectService(t)
	if err := objects.SoftDelete(context.Background(), intruder, fileID); err == nil {
		t.Fatal("cross-tenant delete must fail")
	}
	// 下载审计不得因越权尝试而记录（否则审计被污染成攻击探针日志）。
	if _, ok := f.events.find("file.download"); ok {
		t.Fatal("denied download must not emit file.download")
	}
}

// TestFilestoreSelfScopeOnly 是必备越权用例（FS-05 点名）。
//
// 同租户内两个普通用户之间同样隔离：merchant 范围不等于「同商户全可见」。
func TestFilestoreSelfScopeOnly(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	down := f.newDownloadService(t)
	objects := f.newObjectService(t)

	alice := bizPrincipal("t_acme", "u_alice")
	bob := bizPrincipal("t_acme", "u_bob")

	fileID, _ := f.uploadSingleFile(t, svc, alice, "note.pdf", []byte("%PDF-1.7 alice"))

	if _, err := down.Get(context.Background(), bob, fileID); err == nil {
		t.Fatal("bob must not read alice's file")
	}
	// bob 的列表里不得出现 alice 的文件。
	page, err := objects.List(context.Background(), bob, app.ListQuery{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != 0 {
		t.Fatalf("bob sees %d files, want 0", len(page.Items))
	}
	// alice 自己能读、能列。
	if _, err := down.Get(context.Background(), alice, fileID); err != nil {
		t.Fatalf("alice must read her own file: %v", err)
	}
	page, err = objects.List(context.Background(), alice, app.ListQuery{})
	if err != nil {
		t.Fatalf("list: %v", err)
	}
	if len(page.Items) != 1 {
		t.Fatalf("alice sees %d files, want 1", len(page.Items))
	}
	// A 端运营可跨 owner 查看（运营视图）。
	admin := adminPrincipal("t_acme", "staff_1")
	page, err = objects.List(context.Background(), admin, app.ListQuery{})
	if err != nil {
		t.Fatalf("admin list: %v", err)
	}
	if page.Total != 1 {
		t.Fatalf("admin sees %d files, want 1", page.Total)
	}
}

// TestCompleteRegistersObjectAndCorrectsQuota 覆盖 complete 的配额校正与摘要。
func TestCompleteRegistersObjectAndCorrectsQuota(t *testing.T) {
	body := []byte("%PDF-1.7 actual body, shorter than declared")
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "contract", Filename: "lease.pdf", SizeBytes: 2048,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	f.blobs.put(ticket.Form.Fields["key"], body)

	object, err := svc.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticket.TicketID})
	if err != nil {
		t.Fatalf("complete: %v", err)
	}
	if object.SizeBytes != int64(len(body)) {
		t.Fatalf("size = %d, want %d", object.SizeBytes, len(body))
	}
	if len(object.SHA256) != 64 {
		t.Fatalf("sha256 = %q, want 64 hex chars", object.SHA256)
	}
	if object.Status != "active" {
		t.Fatalf("status = %s, want active", object.Status)
	}
	if object.ContentType != "application/pdf" {
		t.Fatalf("content type = %s, want application/pdf", object.ContentType)
	}
	// 配额按实际大小校正：2048 → 实际字节数，计数 +1。
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != int64(len(body)) {
		t.Fatalf("used = %d, want %d", usage.UsedBytes, len(body))
	}
	if usage.FileCount != 1 {
		t.Fatalf("file count = %d, want 1", usage.FileCount)
	}
	if _, ok := f.events.find("file.upload"); !ok {
		t.Fatalf("file.upload audit missing, got %v", f.events.actions())
	}
	// 审计不得包含文件名。
	event, _ := f.events.find("file.upload")
	for key, value := range event.Attrs {
		if strings.Contains(value, "lease.pdf") || strings.Contains(key, "filename") {
			t.Fatalf("audit must not carry the filename: %s=%s", key, value)
		}
	}
}

// TestCompleteIsIdempotent 覆盖重复 complete 返回同一对象。
func TestCompleteIsIdempotent(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")
	fileID, _ := f.uploadSingleFile(t, svc, p, "a.png", pngBytes())

	// 用同一票据再 complete 一次：必须返回同一 file_id，且计数不翻倍。
	ticketID := ""
	expired, err := f.tickets.ListExpired(context.Background(), f.clock.Now().Add(48*time.Hour), 10)
	if err != nil {
		t.Fatalf("list tickets: %v", err)
	}
	_ = expired
	// 直接构造一个已知票据：重新走一遍签票 + complete 并断言幂等。
	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "avatar", Filename: "b.png", SizeBytes: int64(len(pngBytes())),
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	ticketID = ticket.TicketID
	f.blobs.put(ticket.Form.Fields["key"], pngBytes())
	first, err := svc.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticketID})
	if err != nil {
		t.Fatalf("first complete: %v", err)
	}
	second, err := svc.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticketID})
	if err != nil {
		t.Fatalf("second complete: %v", err)
	}
	if first.FileID != second.FileID {
		t.Fatalf("idempotent complete returned %s then %s", first.FileID, second.FileID)
	}
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.FileCount != 2 {
		// 第一个文件 + 第二个文件 = 2，重复 complete 不得再 +1。
		t.Fatalf("file count = %d, want 2", usage.FileCount)
	}
	_ = fileID
}

// TestCompleteRejectsMissingObject 覆盖「未上传就 complete」的 40900 语义。
func TestCompleteRejectsMissingObject(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "a.pdf", SizeBytes: 10,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	_, err = svc.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticket.TicketID})
	if err == nil {
		t.Fatal("complete without upload must fail")
	}
	var appErr *apperr.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeConflict {
		t.Fatalf("error = %v, want 40900", err)
	}
}

// TestCompleteRejectsMagicMismatch 覆盖魔数与扩展名不一致的拒绝。
func TestCompleteRejectsMagicMismatch(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "avatar", Filename: "fake.png", SizeBytes: 32,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	// PNG 扩展名但内容是 SVG（XSS 载体），必须拒绝。
	f.blobs.put(ticket.Form.Fields["key"], []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`))
	_, err = svc.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticket.TicketID})
	if err == nil {
		t.Fatal("magic mismatch must be rejected")
	}
	var appErr *apperr.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeBadRequest {
		t.Fatalf("error = %v, want 40000", err)
	}
	// 拒绝后必须释放预占并留下审计。
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 0 {
		t.Fatalf("reserved = %d after magic rejection, want 0", usage.UsedBytes)
	}
	if _, ok := f.events.find("file.upload_rejected"); !ok {
		t.Fatalf("file.upload_rejected audit missing, got %v", f.events.actions())
	}
}

// TestMultipartFlow 覆盖分片路径：签票 → 逐片上传 → complete。
func TestMultipartFlow(t *testing.T) {
	f := newFixture(t)
	// 单次上限调小，让 6 MiB 文件走分片；全局上限同步放大。
	zero := int64(0)
	f.cfg.SinglePutMaxBytes = &zero
	f.cfg.PartSizeBytes = 5 << 20
	f.cfg.MaxFileBytes = 64 << 20
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	size := int64(6 << 20) // 6 MiB → 2 片
	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "big.pdf", SizeBytes: size,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	if ticket.Mode != "multipart" {
		t.Fatalf("mode = %s, want multipart", ticket.Mode)
	}
	if ticket.PartCount != 2 {
		t.Fatalf("part count = %d, want 2", ticket.PartCount)
	}
	if len(ticket.PartURLs) != 2 {
		t.Fatalf("part urls = %d, want 2", len(ticket.PartURLs))
	}

	// 客户端逐片上传统一大小（模拟真实分片）；首片带 PDF 魔数。
	first := bytes.Repeat([]byte{0x01}, 5<<20)
	copy(first, "%PDF-1.7")
	second := bytes.Repeat([]byte{0x02}, 1<<20)
	etag1 := f.blobs.addPart(ticket.UploadID, 1, first)
	etag2 := f.blobs.addPart(ticket.UploadID, 2, second)

	object, err := svc.Complete(context.Background(), p, app.CompleteRequest{
		TicketID: ticket.TicketID,
		Parts: []app.CompletedPartInput{
			{PartNumber: 1, ETag: etag1},
			{PartNumber: 2, ETag: etag2},
		},
	})
	if err != nil {
		t.Fatalf("complete multipart: %v", err)
	}
	if object.SizeBytes != size {
		t.Fatalf("size = %d, want %d", object.SizeBytes, size)
	}
}

// TestMultipartRejectsUndersizedMiddlePart 固化 FS-R04：非末片小于 5 MiB 必须拒绝。
func TestMultipartRejectsUndersizedMiddlePart(t *testing.T) {
	f := newFixture(t)
	zero := int64(0)
	f.cfg.SinglePutMaxBytes = &zero
	f.cfg.PartSizeBytes = 5 << 20
	f.cfg.MaxFileBytes = 64 << 20
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "big.pdf", SizeBytes: 6 << 20,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	// 中间片故意只有 1 MiB（低于 S3/MinIO 硬下限 5 MiB）。
	first := bytes.Repeat([]byte{0x01}, 1<<20)
	copy(first, "%PDF-1.7")
	second := bytes.Repeat([]byte{0x02}, 5<<20)
	etag1 := f.blobs.addPart(ticket.UploadID, 1, first)
	etag2 := f.blobs.addPart(ticket.UploadID, 2, second)
	_, err = svc.Complete(context.Background(), p, app.CompleteRequest{
		TicketID: ticket.TicketID,
		Parts: []app.CompletedPartInput{
			{PartNumber: 1, ETag: etag1},
			{PartNumber: 2, ETag: etag2},
		},
	})
	if err == nil {
		t.Fatal("undersized middle part must be rejected")
	}
}

// TestMultipartRejectsPartCountMismatch 覆盖分片数不一致的拒绝。
func TestMultipartRejectsPartCountMismatch(t *testing.T) {
	f := newFixture(t)
	zero := int64(0)
	f.cfg.SinglePutMaxBytes = &zero
	f.cfg.MaxFileBytes = 64 << 20
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "big.pdf", SizeBytes: 6 << 20,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	// 只传 1 片却报 2 片。
	f.blobs.addPart(ticket.UploadID, 1, bytes.Repeat([]byte("%PDF-1.7 "), 5<<20/9))
	_, err = svc.Complete(context.Background(), p, app.CompleteRequest{
		TicketID: ticket.TicketID,
		Parts: []app.CompletedPartInput{
			{PartNumber: 1, ETag: "x"},
			{PartNumber: 2, ETag: "y"},
		},
	})
	if err == nil {
		t.Fatal("part count mismatch must be rejected")
	}
}

// TestAbortReleasesReservation 覆盖放弃上传的预占释放与审计。
func TestAbortReleasesReservation(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "a.pdf", SizeBytes: 512,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	if err := svc.Abort(context.Background(), p, ticket.TicketID); err != nil {
		t.Fatalf("abort: %v", err)
	}
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 0 {
		t.Fatalf("used = %d after abort, want 0", usage.UsedBytes)
	}
	if _, ok := f.events.find("file.upload_aborted"); !ok {
		t.Fatalf("file.upload_aborted audit missing, got %v", f.events.actions())
	}
	// 重复 abort 幂等。
	if err := svc.Abort(context.Background(), p, ticket.TicketID); err != nil {
		t.Fatalf("repeat abort must be idempotent: %v", err)
	}
	// 已放弃的票据不能 complete。
	if _, err := svc.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticket.TicketID}); err == nil {
		t.Fatal("complete after abort must fail")
	}
}

// TestDownloadURLFlow 覆盖下载地址签发与审计顺序。
func TestDownloadURLFlow(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	down := f.newDownloadService(t)
	p := bizPrincipal("t_acme", "u_1001")
	fileID, _ := f.uploadSingleFile(t, svc, p, "report.pdf", []byte("%PDF-1.7 report"))

	url, err := down.OpenURL(context.Background(), p, fileID)
	if err != nil {
		t.Fatalf("open url: %v", err)
	}
	if !strings.HasPrefix(url.URL, "https://cdn.example.com/") {
		t.Fatalf("url = %q", url.URL)
	}
	if url.ExpiresAt.IsZero() {
		t.Fatal("expiry must be set")
	}
	event, ok := f.events.find("file.download")
	if !ok {
		t.Fatalf("file.download audit missing, got %v", f.events.actions())
	}
	// 审计不得携带签名 URL（SEC-05）。
	for key, value := range event.Attrs {
		if strings.Contains(key, "url") || strings.Contains(value, "https://") {
			t.Fatalf("audit must not carry the signed URL: %s=%s", key, value)
		}
	}
}

// TestSoftDeleteAndRestore 覆盖软删 → 恢复的完整回收站生命周期。
func TestSoftDeleteAndRestore(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	objects := f.newObjectService(t)
	p := bizPrincipal("t_acme", "u_1001")
	fileID, key := f.uploadSingleFile(t, svc, p, "a.png", pngBytes())

	usageBefore, _ := f.usage.Get(context.Background(), "t_acme")

	if err := objects.SoftDelete(context.Background(), p, fileID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	// 软删不释放配额（对象仍在桶里）。
	usageAfter, _ := f.usage.Get(context.Background(), "t_acme")
	if usageAfter.UsedBytes != usageBefore.UsedBytes {
		t.Fatalf("soft delete changed usage: %d → %d", usageBefore.UsedBytes, usageAfter.UsedBytes)
	}
	// 桶内对象仍在。
	if _, err := f.blobs.Stat(context.Background(), f.bucket, key); err != nil {
		t.Fatalf("object must remain in the bucket after soft delete: %v", err)
	}
	// 软删后不可下载。
	down := f.newDownloadService(t)
	if _, err := down.OpenURL(context.Background(), p, fileID); err == nil {
		t.Fatal("soft-deleted file must not be downloadable")
	}
	if _, ok := f.events.find("file.delete"); !ok {
		t.Fatalf("file.delete audit missing, got %v", f.events.actions())
	}

	// 恢复后重新可下载。
	if err := objects.Restore(context.Background(), p, fileID); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if _, err := down.OpenURL(context.Background(), p, fileID); err != nil {
		t.Fatalf("restored file must be downloadable: %v", err)
	}
	if _, ok := f.events.find("file.restore"); !ok {
		t.Fatalf("file.restore audit missing, got %v", f.events.actions())
	}
}

// TestSoftDeleteZeroRetentionPurges 覆盖 trash_retention_days=0 的物理删除。
func TestSoftDeleteZeroRetentionPurges(t *testing.T) {
	f := newFixture(t)
	f.cfg.TrashRetentionDays = ptr(0)
	svc := f.newUploadService(t)
	objects := f.newObjectService(t)
	p := bizPrincipal("t_acme", "u_1001")
	fileID, key := f.uploadSingleFile(t, svc, p, "a.png", pngBytes())

	if err := objects.SoftDelete(context.Background(), p, fileID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	// 0 天保留 → 对象被删、配额释放。
	if _, err := f.blobs.Stat(context.Background(), f.bucket, key); err == nil {
		t.Fatal("object must be deleted when retention is zero")
	}
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 0 {
		t.Fatalf("used = %d after purge, want 0", usage.UsedBytes)
	}
}

// TestSweepPurgesExpiredTrash 覆盖 sweep 对回收站到期对象的清理。
func TestSweepPurgesExpiredTrash(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	objects := f.newObjectService(t)
	p := bizPrincipal("t_acme", "u_1001")
	fileID, key := f.uploadSingleFile(t, svc, p, "a.png", pngBytes())

	if err := objects.SoftDelete(context.Background(), p, fileID); err != nil {
		t.Fatalf("soft delete: %v", err)
	}
	f.clock.advance(31 * 24 * time.Hour)

	sweep, err := app.NewSweepService(app.SweepDependencies{
		Objects: f.objects,
		Tickets: f.tickets,
		Usage:   f.usage,
		Blobs:   f.blobs,
		Clock:   f.clock,
		Audit:   f.events,
		IDs:     f.ids,
		Logger:  nil,
	}, app.UploadOptions{Config: f.cfg, Bucket: f.bucket, Service: f.service})
	if err != nil {
		t.Fatalf("new sweep service: %v", err)
	}
	report, err := sweep.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if report.TrashPurged != 1 {
		t.Fatalf("trash purged = %d, want 1", report.TrashPurged)
	}
	if _, err := f.blobs.Stat(context.Background(), f.bucket, key); err == nil {
		t.Fatal("object must be deleted by sweep")
	}
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 0 {
		t.Fatalf("used = %d after sweep, want 0", usage.UsedBytes)
	}
	if _, ok := f.events.find("file.purge"); !ok {
		t.Fatalf("file.purge audit missing, got %v", f.events.actions())
	}
}

// TestSweepExpiresStaleTickets 覆盖过期票据清理与预占释放。
func TestSweepExpiresStaleTickets(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "a.pdf", SizeBytes: 256,
	})
	if err != nil {
		t.Fatalf("create ticket: %v", err)
	}
	_ = ticket
	// 推进到票据过期之后。
	f.clock.advance(f.cfg.TicketTTL + time.Minute)

	sweep, err := app.NewSweepService(app.SweepDependencies{
		Objects: f.objects, Tickets: f.tickets, Usage: f.usage, Blobs: f.blobs,
		Clock: f.clock, Audit: f.events, IDs: f.ids,
	}, app.UploadOptions{Config: f.cfg, Bucket: f.bucket, Service: f.service})
	if err != nil {
		t.Fatalf("new sweep service: %v", err)
	}
	report, err := sweep.RunOnce(context.Background())
	if err != nil {
		t.Fatalf("sweep: %v", err)
	}
	if report.TicketsExpired != 1 {
		t.Fatalf("tickets expired = %d, want 1", report.TicketsExpired)
	}
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 0 {
		t.Fatalf("used = %d after ticket expiry, want 0", usage.UsedBytes)
	}
}

// TestAuditFailureBlocksUpload 覆盖 AUD-03：审计失败必须让关键动作失败。
func TestAuditFailureBlocksUpload(t *testing.T) {
	f := newFixture(t)
	f.events.err = errors.New("outbox down")
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")

	ticket, err := svc.CreateTicket(context.Background(), p, app.CreateTicketRequest{
		Category: "attachment", Filename: "a.pdf", SizeBytes: 16,
	})
	if err != nil {
		// 签票本身不写审计（拒绝才写），因此不应失败。
		t.Fatalf("create ticket must not depend on audit: %v", err)
	}
	f.blobs.put(ticket.Form.Fields["key"], []byte("%PDF-1.7 audit"))
	if _, err := svc.Complete(context.Background(), p, app.CompleteRequest{TicketID: ticket.TicketID}); err == nil {
		t.Fatal("complete must fail when audit emission fails")
	}
}

// TestTenantPurgeBoundary 覆盖 ENT-15 边界的对象与用量清理。
func TestTenantPurgeBoundary(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)
	p := bizPrincipal("t_acme", "u_1001")
	_, key := f.uploadSingleFile(t, svc, p, "a.png", pngBytes())

	boundary, err := app.NewTenantPurgeBoundary(f.objects, f.usage, f.blobs, f.clock, app.PurgeBoundaryOptions{
		Audit: f.events, IDs: f.ids, Bucket: f.bucket, Service: f.service,
	})
	if err != nil {
		t.Fatalf("new boundary: %v", err)
	}
	if boundary.Name() != "file_object" {
		t.Fatalf("boundary name = %q, want file_object", boundary.Name())
	}
	rows, err := boundary.Purge(context.Background(), "t_acme", 10)
	if err != nil {
		t.Fatalf("purge: %v", err)
	}
	if rows != 1 {
		t.Fatalf("rows = %d, want 1", rows)
	}
	if _, err := f.blobs.Stat(context.Background(), f.bucket, key); err == nil {
		t.Fatal("object must be deleted by the boundary")
	}
	usage, _ := f.usage.Get(context.Background(), "t_acme")
	if usage.UsedBytes != 0 {
		t.Fatalf("used = %d after tenant purge, want 0", usage.UsedBytes)
	}
	event, ok := f.events.find("file.purge")
	if !ok {
		t.Fatalf("file.purge audit missing, got %v", f.events.actions())
	}
	if event.Attrs["reason"] != "tenant_purge" {
		t.Fatalf("reason = %q, want tenant_purge", event.Attrs["reason"])
	}
	// 幂等：重跑不再计行。
	rows, err = boundary.Purge(context.Background(), "t_acme", 10)
	if err != nil {
		t.Fatalf("repeat purge: %v", err)
	}
	if rows != 0 {
		t.Fatalf("repeat purge rows = %d, want 0", rows)
	}
}

// TestCrossTenantScopeDenied 覆盖 authz 快照范围（ENT-12）与主体租户不符。
func TestPrincipalRequiresTenant(t *testing.T) {
	f := newFixture(t)
	svc := f.newUploadService(t)

	_, err := svc.CreateTicket(context.Background(), app.Principal{OwnerID: "u_1", Channel: "biz"}, app.CreateTicketRequest{
		Category: "avatar", Filename: "a.png", SizeBytes: 10,
	})
	if err == nil {
		t.Fatal("principal without tenant must be rejected")
	}
	var appErr *apperr.AppError
	if !errors.As(err, &appErr) || appErr.Code != apperr.CodeForbidden {
		t.Fatalf("error = %v, want 40300", err)
	}
}

// pngBytes 返回带 PNG 魔数的合法样本。
func pngBytes() []byte {
	return append([]byte{0x89, 'P', 'N', 'G', 0x0D, 0x0A, 0x1A, 0x0A}, []byte("fake png body")...)
}
