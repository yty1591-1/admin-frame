package app_test

import (
	"context"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
)

// fakeBlob 是 domain.BlobStore 的内存实现，供 app 层用例测试使用。
//
// 刻意模拟真实驱动的三处行为差异，否则用例会掩盖生产缺陷：
//  1. 「未上传」返回 ErrObjectMissing 而不是空对象；
//  2. 分片模式必须先 CreateMultipart 才有 uploadID；
//  3. Delete 幂等（对象不存在也成功）。
type fakeBlob struct {
	mu          sync.Mutex
	objects     map[string][]byte
	parts       map[string]map[int32]fakePart
	uploadID    int
	presignErr  error
	statErr     error
	deleteErr   error
	partListErr error
	completeErr error
}

type fakePart struct {
	size int64
	etag string
	body []byte
}

func newFakeBlob() *fakeBlob {
	return &fakeBlob{objects: make(map[string][]byte), parts: make(map[string]map[int32]fakePart)}
}

// put 直接写入对象（模拟客户端直传成功）。
func (f *fakeBlob) put(key string, body []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.objects[key] = append([]byte(nil), body...)
}

// Stat 实现 domain.BlobStore。
func (f *fakeBlob) Stat(_ context.Context, _, key string) (domain.BlobInfo, error) {
	if f.statErr != nil {
		return domain.BlobInfo{}, f.statErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.objects[key]
	if !ok {
		return domain.BlobInfo{}, fmt.Errorf("%w: %s", domain.ErrObjectMissing, key)
	}
	return domain.BlobInfo{Size: int64(len(body)), ContentType: "application/octet-stream", ETag: etagOf(body)}, nil
}

// OpenHead 实现 domain.BlobStore。
func (f *fakeBlob) OpenHead(_ context.Context, _, key string, n int) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.objects[key]
	if !ok {
		return nil, fmt.Errorf("%w: %s", domain.ErrObjectMissing, key)
	}
	if len(body) < n {
		return body, nil
	}
	return body[:n], nil
}

// Open 实现 domain.BlobStore。
func (f *fakeBlob) Open(_ context.Context, _, key string) (io.ReadCloser, domain.BlobInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	body, ok := f.objects[key]
	if !ok {
		return nil, domain.BlobInfo{}, fmt.Errorf("%w: %s", domain.ErrObjectMissing, key)
	}
	return io.NopCloser(strings.NewReader(string(body))),
		domain.BlobInfo{Size: int64(len(body)), ETag: etagOf(body)}, nil
}

// Delete 实现 domain.BlobStore：幂等。
func (f *fakeBlob) Delete(_ context.Context, _, key string) error {
	if f.deleteErr != nil {
		return f.deleteErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.objects, key)
	return nil
}

// PresignGet 实现 domain.BlobStore。
func (f *fakeBlob) PresignGet(_ context.Context, _, key string, ttl time.Duration) (string, time.Time, error) {
	if f.presignErr != nil {
		return "", time.Time{}, f.presignErr
	}
	return "https://cdn.example.com/" + key + "?sig=fake", time.Now().UTC().Add(ttl), nil
}

// SignPostPolicy 实现 domain.BlobStore。
func (f *fakeBlob) SignPostPolicy(_ context.Context, req domain.PostPolicyRequest) (domain.PostPolicyForm, error) {
	if f.presignErr != nil {
		return domain.PostPolicyForm{}, f.presignErr
	}
	return domain.PostPolicyForm{
		URL: "https://bucket.example.com",
		Fields: map[string]string{
			"key":             req.Key,
			"Content-Type":    req.ContentType,
			"policy":          "fake-policy",
			"x-amz-signature": "fake-signature",
			// 把 content-length-range 记进字段，便于断言 min/max 被正确传入。
			"x-fake-min-bytes": fmt.Sprintf("%d", req.MinBytes),
			"x-fake-max-bytes": fmt.Sprintf("%d", req.MaxBytes),
		},
		ExpiresAt: time.Now().UTC().Add(req.Expiry),
	}, nil
}

// CreateMultipart 实现 domain.BlobStore。
func (f *fakeBlob) CreateMultipart(_ context.Context, _, key, _ string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.uploadID++
	uploadID := fmt.Sprintf("upload-%d", f.uploadID)
	f.parts[uploadID] = make(map[int32]fakePart)
	f.uploadKey(uploadID, key)
	return uploadID, nil
}

// uploadKeys 记录 uploadID 对应的对象键，供测试写入分片。
var (
	uploadKeys   = map[string]string{}
	uploadKeysMu sync.Mutex
)

// uploadKey 记录 uploadID → key 的映射（测试辅助）。
func (f *fakeBlob) uploadKey(uploadID, key string) {
	uploadKeysMu.Lock()
	defer uploadKeysMu.Unlock()
	uploadKeys[uploadID] = key
}

// addPart 写入一个已上传分片（模拟客户端逐片直传）。
func (f *fakeBlob) addPart(uploadID string, partNumber int32, body []byte) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	etag := etagOf(body)
	if f.parts[uploadID] == nil {
		f.parts[uploadID] = make(map[int32]fakePart)
	}
	f.parts[uploadID][partNumber] = fakePart{size: int64(len(body)), etag: etag, body: append([]byte(nil), body...)}
	return etag
}

// PresignUploadPart 实现 domain.BlobStore。
func (f *fakeBlob) PresignUploadPart(_ context.Context, _, key, uploadID string, partNumber int32, _ time.Duration) (string, error) {
	if f.presignErr != nil {
		return "", f.presignErr
	}
	if _, ok := f.parts[uploadID]; !ok {
		return "", fmt.Errorf("%w: unknown upload session %s", domain.ErrStorageUnavailable, uploadID)
	}
	return fmt.Sprintf("https://upload.example.com/%s?part=%d", key, partNumber), nil
}

// ListParts 实现 domain.BlobStore。
func (f *fakeBlob) ListParts(_ context.Context, _, _, uploadID string) ([]domain.UploadedPart, error) {
	if f.partListErr != nil {
		return nil, f.partListErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	parts := f.parts[uploadID]
	out := make([]domain.UploadedPart, 0, len(parts))
	for number, part := range parts {
		out = append(out, domain.UploadedPart{PartNumber: number, Size: part.size, ETag: part.etag})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PartNumber < out[j].PartNumber })
	return out, nil
}

// CompleteMultipart 实现 domain.BlobStore：合并分片为对象。
func (f *fakeBlob) CompleteMultipart(_ context.Context, _, key, uploadID string, parts []domain.CompletedPart) (domain.BlobInfo, error) {
	if f.completeErr != nil {
		return domain.BlobInfo{}, f.completeErr
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	stored, ok := f.parts[uploadID]
	if !ok {
		return domain.BlobInfo{}, fmt.Errorf("%w: unknown upload session %s", domain.ErrStorageUnavailable, uploadID)
	}
	var total int64
	merged := make([]byte, 0, 1<<20)
	for _, part := range parts {
		actual, exists := stored[part.PartNumber]
		if !exists {
			return domain.BlobInfo{}, fmt.Errorf("%w: part %d is missing", domain.ErrObjectMissing, part.PartNumber)
		}
		total += actual.size
		merged = append(merged, actual.body...)
	}
	f.objects[key] = merged
	delete(f.parts, uploadID)
	return domain.BlobInfo{Size: total, ETag: etagOf(merged)}, nil
}

// AbortMultipart 实现 domain.BlobStore：幂等。
func (f *fakeBlob) AbortMultipart(_ context.Context, _, _, uploadID string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.parts, uploadID)
	return nil
}

// etagOf 生成稳定的伪 ETag（内容摘要前 8 字节十六进制）。
func etagOf(body []byte) string {
	if len(body) == 0 {
		return "d41d8cd98f00b204"
	}
	if len(body) < 8 {
		return fmt.Sprintf("%016x", body)
	}
	return fmt.Sprintf("%x", body[:8])
}
