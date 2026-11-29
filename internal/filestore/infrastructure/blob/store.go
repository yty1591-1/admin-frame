package blob

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/admin-frame/admin-frame/internal/filestore/domain"
	storagepkg "github.com/admin-frame/admin-frame/pkg/storage"
)

// Store 是 domain.BlobStore 的 pkg/storage 适配实现。
//
// 单桶形态：Bucket 参数与 Store 的实例一一对应。上层（runtime）按
// filestore.bucket 选好 Store 再构造本适配层，因此这里忽略 bucket 参数，
// 但保留签名——将来多桶时只需按 bucket 分派，不动端口契约。
type Store struct {
	store storagepkg.Store
}

// NewStore 构造适配层；空 Store 拒绝（装配期 fail-fast）。
func NewStore(store storagepkg.Store) (*Store, error) {
	if store == nil {
		return nil, errors.New("filestore blob adapter requires a storage store")
	}
	return &Store{store: store}, nil
}

// Capabilities 报告底层 Store 支持的可选能力，供装配期校验。
type Capabilities struct {
	// PostPolicy 支持签发 POST Policy 单次直传表单。
	PostPolicy bool
	// PartPresign 支持为分片签发直传 URL。
	PartPresign bool
	// PartList 支持列举已上传分片（合并前硬校验的前提）。
	PartList bool
	// PresignGet 支持签发下载地址。
	PresignGet bool
}

// Capabilities 探测底层能力（不改变状态，可在装配期反复调用）。
func (s *Store) Capabilities() Capabilities {
	var caps Capabilities
	if s == nil || s.store == nil {
		return caps
	}
	_, caps.PostPolicy = storagepkg.AsPostPolicy(s.store)
	_, caps.PartPresign = storagepkg.AsPartPresigner(s.store)
	_, caps.PartList = storagepkg.AsPartLister(s.store)
	_, caps.PresignGet = storagepkg.AsPresigner(s.store)
	return caps
}

// Stat 实现 domain.BlobStore。
func (s *Store) Stat(ctx context.Context, bucket, key string) (domain.BlobInfo, error) {
	info, err := s.store.Stat(ctx, key)
	if err != nil {
		return domain.BlobInfo{}, translate(err)
	}
	return domain.BlobInfo{Size: info.Size, ContentType: info.ContentType, ETag: info.ETag}, nil
}

// OpenHead 实现 domain.BlobStore：读取对象头部至多 n 字节。
//
// 用 Get + 限长读，而不是新增库方法：`Store` 契约里没有「读前缀」能力，
// 而魔数校验只需 8 字节，Get 后的流会被立即关闭，代价可接受。读取失败
// 单独归为 ErrObjectMissing——魔数校验失败与「对象还没上传」是两种
// 不同的业务处置（前者 rejected，后者 40900 可重试）。
func (s *Store) OpenHead(ctx context.Context, bucket, key string, n int) ([]byte, error) {
	if n <= 0 {
		return nil, nil
	}
	reader, _, err := s.store.Get(ctx, key)
	if err != nil {
		return nil, translate(err)
	}
	defer func() { _ = reader.Close() }()

	head := make([]byte, n)
	read, rerr := io.ReadFull(reader, head)
	switch {
	case rerr == nil:
		return head, nil
	case errors.Is(rerr, io.EOF), errors.Is(rerr, io.ErrUnexpectedEOF):
		// 对象小于 n 字节：返回实际读到的前缀，由调用方按「样本较短」判定。
		return head[:read], nil
	default:
		return nil, fmt.Errorf("%w: read object head: %v", domain.ErrStorageUnavailable, rerr)
	}
}

// Open 实现 domain.BlobStore：打开对象全文流（complete 阶段算摘要用）。
func (s *Store) Open(ctx context.Context, bucket, key string) (io.ReadCloser, domain.BlobInfo, error) {
	reader, info, err := s.store.Get(ctx, key)
	if err != nil {
		return nil, domain.BlobInfo{}, translate(err)
	}
	return reader, domain.BlobInfo{Size: info.Size, ContentType: info.ContentType, ETag: info.ETag}, nil
}

// Delete 实现 domain.BlobStore：对象不存在视为成功（幂等）。
//
// sweep 与租户处置会重复删除同一键（重跑幂等），把「不存在」当失败会
// 让重跑永远无法收敛。
func (s *Store) Delete(ctx context.Context, bucket, key string) error {
	err := s.store.Delete(ctx, key)
	if err == nil || errors.Is(err, storagepkg.ErrNotFound) {
		return nil
	}
	return translate(err)
}

// PresignGet 实现 domain.BlobStore。
func (s *Store) PresignGet(ctx context.Context, bucket, key string, ttl time.Duration) (string, time.Time, error) {
	presigner, ok := storagepkg.AsPresigner(s.store)
	if !ok {
		return "", time.Time{}, fmt.Errorf("%w: driver does not support presigned download", domain.ErrStorageUnavailable)
	}
	url, err := presigner.PresignGet(ctx, key, ttl)
	if err != nil {
		return "", time.Time{}, translate(err)
	}
	return url, time.Now().UTC().Add(ttl), nil
}

// SignPostPolicy 实现 domain.BlobStore。
func (s *Store) SignPostPolicy(ctx context.Context, req domain.PostPolicyRequest) (domain.PostPolicyForm, error) {
	signer, ok := storagepkg.AsPostPolicy(s.store)
	if !ok {
		return domain.PostPolicyForm{}, fmt.Errorf(
			"%w: driver does not support POST Policy single upload", domain.ErrStorageUnavailable)
	}
	policy, err := signer.SignPostPolicy(ctx, req.Key, storagepkg.PostPolicyOptions{
		ContentType: req.ContentType,
		MinBytes:    req.MinBytes,
		MaxBytes:    req.MaxBytes,
		Expiry:      req.Expiry,
	})
	if err != nil {
		return domain.PostPolicyForm{}, translate(err)
	}
	fields := make(map[string]string, len(policy.Fields))
	for key, value := range policy.Fields {
		fields[key] = value
	}
	return domain.PostPolicyForm{URL: policy.URL, Fields: fields, ExpiresAt: policy.ExpiresAt.UTC()}, nil
}

// CreateMultipart 实现 domain.BlobStore。
func (s *Store) CreateMultipart(ctx context.Context, bucket, key, contentType string) (string, error) {
	uploader, ok := storagepkg.AsMultipart(s.store)
	if !ok {
		return "", fmt.Errorf("%w: driver does not support multipart upload", domain.ErrStorageUnavailable)
	}
	uploadID, err := uploader.CreateMultipart(ctx, key, storagepkg.PutOptions{ContentType: contentType})
	if err != nil {
		return "", translate(err)
	}
	return uploadID, nil
}

// PresignUploadPart 实现 domain.BlobStore。
func (s *Store) PresignUploadPart(ctx context.Context, bucket, key, uploadID string, partNumber int32, ttl time.Duration) (string, error) {
	presigner, ok := storagepkg.AsPartPresigner(s.store)
	if !ok {
		return "", fmt.Errorf("%w: driver does not support presigned part upload", domain.ErrStorageUnavailable)
	}
	url, err := presigner.PresignUploadPart(ctx, key, uploadID, partNumber, ttl)
	if err != nil {
		return "", translate(err)
	}
	return url, nil
}

// ListParts 实现 domain.BlobStore。
func (s *Store) ListParts(ctx context.Context, bucket, key, uploadID string) ([]domain.UploadedPart, error) {
	lister, ok := storagepkg.AsPartLister(s.store)
	if !ok {
		return nil, fmt.Errorf("%w: driver does not support listing parts", domain.ErrStorageUnavailable)
	}
	parts, err := lister.ListParts(ctx, key, uploadID)
	if err != nil {
		return nil, translate(err)
	}
	out := make([]domain.UploadedPart, 0, len(parts))
	for _, part := range parts {
		out = append(out, domain.UploadedPart{PartNumber: part.PartNumber, Size: part.Size, ETag: part.ETag})
	}
	return out, nil
}

// CompleteMultipart 实现 domain.BlobStore。
func (s *Store) CompleteMultipart(ctx context.Context, bucket, key, uploadID string, parts []domain.CompletedPart) (domain.BlobInfo, error) {
	uploader, ok := storagepkg.AsMultipart(s.store)
	if !ok {
		return domain.BlobInfo{}, fmt.Errorf("%w: driver does not support multipart upload", domain.ErrStorageUnavailable)
	}
	converted := make([]storagepkg.CompletedPart, 0, len(parts))
	for _, part := range parts {
		converted = append(converted, storagepkg.CompletedPart{PartNumber: part.PartNumber, ETag: part.ETag})
	}
	info, err := uploader.CompleteMultipart(ctx, key, uploadID, converted)
	if err != nil {
		return domain.BlobInfo{}, translate(err)
	}
	return domain.BlobInfo{Size: info.Size, ContentType: info.ContentType, ETag: info.ETag}, nil
}

// AbortMultipart 实现 domain.BlobStore：幂等。
func (s *Store) AbortMultipart(ctx context.Context, bucket, key, uploadID string) error {
	uploader, ok := storagepkg.AsMultipart(s.store)
	if !ok {
		return fmt.Errorf("%w: driver does not support multipart upload", domain.ErrStorageUnavailable)
	}
	err := uploader.AbortMultipart(ctx, key, uploadID)
	if err == nil || errors.Is(err, storagepkg.ErrNotFound) {
		return nil
	}
	return translate(err)
}

// translate 把库层错误翻译为领域哨兵错误。
//
// 不保留原始错误文本：`storage: ...` 属于基础设施措辞，泄漏到 transport
// 会让客户端看到内部依赖名（docs/filestore.md §7.3）。
func translate(err error) error {
	if err == nil {
		return nil
	}
	switch {
	case errors.Is(err, storagepkg.ErrNotFound):
		return fmt.Errorf("%w: object is missing in the bucket", domain.ErrObjectMissing)
	case errors.Is(err, storagepkg.ErrTooLarge):
		return fmt.Errorf("%w: object exceeds the storage limit", domain.ErrSizeRejected)
	case errors.Is(err, storagepkg.ErrInvalidKey):
		return fmt.Errorf("%w: object key is invalid", domain.ErrInvalidArgument)
	case errors.Is(err, storagepkg.ErrUnsupported), errors.Is(err, storagepkg.ErrUnknownDriver):
		return fmt.Errorf("%w: storage capability is unavailable", domain.ErrStorageUnavailable)
	default:
		return fmt.Errorf("%w: %v", domain.ErrStorageUnavailable, err)
	}
}
