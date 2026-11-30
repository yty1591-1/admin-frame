package rest

import (
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/app"
	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// ticketRequest 是申请直传票据的请求体（三端字段一致；归属由令牌决定）。
type ticketRequest struct {
	Category    string `json:"category"`
	Filename    string `json:"filename"`
	SizeBytes   int64  `json:"size_bytes"`
	ContentType string `json:"content_type,omitempty"`
}

// completeRequest 是确认上传的请求体。
type completeRequest struct {
	Parts []completePart `json:"parts,omitempty"`
}

// completePart 是客户端回传的分片信息。
type completePart struct {
	PartNumber int32  `json:"part_number"`
	ETag       string `json:"etag"`
}

// fileObjectView 是按端裁剪前的完整视图；序列化时由 to*View 决定字段。
type fileObjectView struct {
	FileID      string  `json:"file_id"`
	TenantID    string  `json:"tenant_id,omitempty"`
	OwnerID     string  `json:"owner_id,omitempty"`
	Category    string  `json:"category"`
	Filename    string  `json:"filename"`
	ContentType string  `json:"content_type"`
	SizeBytes   int64   `json:"size_bytes"`
	SHA256      string  `json:"sha256,omitempty"`
	Status      string  `json:"status"`
	Bucket      string  `json:"bucket,omitempty"`
	ExpiresAt   *string `json:"expires_at,omitempty"`
	CreatedAt   string  `json:"created_at"`
	UpdatedAt   *string `json:"updated_at,omitempty"`
}

// fileObjectListData 与 OpenAPI FileObjectListData 对齐（limit/offset）。
type fileObjectListData struct {
	Items  []fileObjectView `json:"items"`
	Total  int              `json:"total"`
	Limit  int              `json:"limit"`
	Offset int              `json:"offset"`
}

// ticketView 是票据响应。
type ticketView struct {
	TicketID  string          `json:"ticket_id"`
	FileID    string          `json:"file_id"`
	Mode      string          `json:"mode"`
	Category  string          `json:"category"`
	ExpiresAt string          `json:"expires_at"`
	Form      *ticketFormView `json:"form,omitempty"`
	UploadID  string          `json:"upload_id,omitempty"`
	PartSize  int64           `json:"part_size,omitempty"`
	PartCount int             `json:"part_count,omitempty"`
	PartURLs  []string        `json:"part_urls,omitempty"`
}

// ticketFormView 是 POST Policy 表单物料。
type ticketFormView struct {
	URL    string            `json:"url"`
	Fields map[string]string `json:"fields"`
}

// downloadURLView 是下载地址响应。
type downloadURLView struct {
	URL         string `json:"url"`
	ExpiresAt   string `json:"expires_at"`
	Filename    string `json:"filename"`
	ContentType string `json:"content_type,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
}

// storageUsageView 是 A 端用量行。
type storageUsageView struct {
	TenantID  string `json:"tenant_id"`
	UsedBytes int64  `json:"used_bytes"`
	FileCount int64  `json:"file_count"`
	UpdatedAt string `json:"updated_at"`
}

// storageUsageListData 是 A 端用量列表。
type storageUsageListData struct {
	Items []storageUsageView `json:"items"`
	Total int                `json:"total"`
}

// toAdminObject 映射 A 端视图（含 tenant_id / owner_id / bucket / sha256）。
func toAdminObject(object domain.FileObject) fileObjectView {
	view := baseObject(object)
	view.TenantID = object.TenantID
	view.OwnerID = object.OwnerID
	view.Bucket = object.Bucket
	view.SHA256 = object.SHA256
	if !object.UpdatedAt.IsZero() {
		updated := object.UpdatedAt.UTC().Format(time.RFC3339)
		view.UpdatedAt = &updated
	}
	return view
}

// toBizObject 映射 B 端视图（无 bucket；可含 owner_id / sha256）。
func toBizObject(object domain.FileObject) fileObjectView {
	view := baseObject(object)
	view.OwnerID = object.OwnerID
	view.SHA256 = object.SHA256
	if !object.UpdatedAt.IsZero() {
		updated := object.UpdatedAt.UTC().Format(time.RFC3339)
		view.UpdatedAt = &updated
	}
	return view
}

// toCObject 映射 C 端最小化视图（无归属、无内部键、无 sha256）。
func toCObject(object domain.FileObject) fileObjectView {
	view := baseObject(object)
	// C 端只暴露 active / deleted；其它状态在用例层已 404。
	if view.Status != string(domain.StatusActive) && view.Status != string(domain.StatusDeleted) {
		view.Status = string(domain.StatusActive)
	}
	return view
}

// baseObject 填充三端共有字段。
func baseObject(object domain.FileObject) fileObjectView {
	view := fileObjectView{
		FileID:      object.FileID,
		Category:    object.Category.String(),
		Filename:    object.Filename,
		ContentType: object.ContentType,
		SizeBytes:   object.SizeBytes,
		Status:      object.Status.String(),
		CreatedAt:   object.CreatedAt.UTC().Format(time.RFC3339),
	}
	if !object.ExpiresAt.IsZero() {
		expires := object.ExpiresAt.UTC().Format(time.RFC3339)
		view.ExpiresAt = &expires
	}
	return view
}

// toTicketView 映射票据响应（含签名字段；调用方不得把 URL 写入日志）。
func toTicketView(result app.TicketResult) ticketView {
	view := ticketView{
		TicketID:  result.TicketID,
		FileID:    result.FileID,
		Mode:      result.Mode.String(),
		Category:  result.Category.String(),
		ExpiresAt: result.ExpiresAt.UTC().Format(time.RFC3339),
	}
	if result.Form != nil {
		view.Form = &ticketFormView{
			URL:    result.Form.URL,
			Fields: result.Form.Fields,
		}
	}
	if result.Mode == domain.ModeMultipart {
		view.UploadID = result.UploadID
		view.PartSize = result.PartSize
		view.PartCount = result.PartCount
		view.PartURLs = result.PartURLs
	}
	return view
}

// toDownloadURL 映射下载地址；minimal=true 时省略 content_type / size_bytes（C 端）。
func toDownloadURL(url app.DownloadURL, minimal bool) downloadURLView {
	view := downloadURLView{
		URL:       url.URL,
		ExpiresAt: url.ExpiresAt.UTC().Format(time.RFC3339),
		Filename:  url.Filename,
	}
	if !minimal {
		view.ContentType = url.ContentType
		view.SizeBytes = url.SizeBytes
	}
	return view
}

// toUsageView 映射用量行。
func toUsageView(usage domain.Usage) storageUsageView {
	return storageUsageView{
		TenantID:  usage.TenantID,
		UsedBytes: usage.UsedBytes,
		FileCount: usage.FileCount,
		UpdatedAt: usage.UpdatedAt.UTC().Format(time.RFC3339),
	}
}

// toCompleteParts 转换分片清单。
func toCompleteParts(parts []completePart) []app.CompletedPartInput {
	out := make([]app.CompletedPartInput, 0, len(parts))
	for _, part := range parts {
		out = append(out, app.CompletedPartInput{
			PartNumber: part.PartNumber,
			ETag:       part.ETag,
		})
	}
	return out
}
