package oss

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // 阿里云 OSS PostObject 协议规定用 HMAC-SHA1，无法替换
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	alioss "github.com/aliyun/alibabacloud-oss-go-sdk-v2/oss"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

// ossPolicyExpirationLayout OSS policy 的 expiration 必须是 ISO8601（带 Z）。
const ossPolicyExpirationLayout = "2006-01-02T15:04:05.000Z"

// ossPostPolicyDoc 是 OSS PostObject 的 policy 文档。
//
// 字段名与顺序由协议决定：conditions 是数组，元素可以是
// {"key":"value"}（精确匹配）或 ["content-length-range", min, max]。
type ossPostPolicyDoc struct {
	Expiration string `json:"expiration"`
	Conditions []any  `json:"conditions"`
}

// SignPostPolicy 实现 storage.PostPolicySigner（原生 SDK 路径）。
//
// alibabacloud-oss-go-sdk-v2 不提供 PostObject 策略签名 API，因此这里按
// 官方协议自行构造 policy 并用 HMAC-SHA1 签名。这是纯计算，无网络往返，
// 可用固定 AK/SK + 固定 policy 与官方示例逐字节比对（见 postpolicy_test.go）。
func (s *Store) SignPostPolicy(ctx context.Context, key string, opts storage.PostPolicyOptions) (storage.PostPolicy, error) {
	if err := s.ready(ctx); err != nil {
		return storage.PostPolicy{}, err
	}
	if err := storage.ValidateKey(key); err != nil {
		return storage.PostPolicy{}, err
	}
	if s.ak == "" || s.sk == "" {
		return storage.PostPolicy{}, fmt.Errorf("%w: oss post policy requires access_key and secret_key", storage.ErrInvalidConfig)
	}
	expiry := opts.Expiry
	if expiry <= 0 {
		expiry = s.putTTL
	}
	if expiry <= 0 {
		return storage.PostPolicy{}, storage.ErrInvalidConfig
	}
	expiresAt := time.Now().Add(expiry).UTC()

	ct := opts.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}

	conditions := make([]any, 0, 4)
	conditions = append(conditions, map[string]string{"bucket": s.bucket})
	conditions = append(conditions, map[string]string{"key": key})
	conditions = append(conditions, map[string]string{"Content-Type": ct})
	if opts.MaxBytes > 0 {
		minBytes := opts.MinBytes
		if minBytes < 0 {
			minBytes = 0
		}
		conditions = append(conditions, []any{"content-length-range", minBytes, opts.MaxBytes})
	}
	metaKeys := make([]string, 0, len(opts.Metadata))
	for k := range opts.Metadata {
		metaKeys = append(metaKeys, k)
	}
	sort.Strings(metaKeys)
	for _, k := range metaKeys {
		conditions = append(conditions, map[string]string{"x-oss-meta-" + k: opts.Metadata[k]})
	}

	doc := ossPostPolicyDoc{
		Expiration: expiresAt.Format(ossPolicyExpirationLayout),
		Conditions: conditions,
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		return storage.PostPolicy{}, err
	}
	policy := base64.StdEncoding.EncodeToString(raw)

	mac := hmac.New(sha1.New, []byte(s.sk))
	mac.Write([]byte(policy))
	signature := base64.StdEncoding.EncodeToString(mac.Sum(nil))

	fields := map[string]string{
		"key":                   key,
		"policy":                policy,
		"OSSAccessKeyId":        s.ak,
		"signature":             signature,
		"Content-Type":          ct,
		"success_action_status": "200",
	}
	for k, v := range opts.Metadata {
		fields["x-oss-meta-"+k] = v
	}

	return storage.PostPolicy{
		URL:       s.postURL(),
		Fields:    fields,
		FileField: "file",
		ExpiresAt: expiresAt,
	}, nil
}

// postURL 返回 PostObject 的表单提交地址（bucket 的根）。
func (s *Store) postURL() string {
	if s.endpoint != "" {
		base := strings.TrimRight(s.endpoint, "/")
		if strings.Contains(base, "://") {
			return base
		}
		return "https://" + s.bucket + "." + base
	}
	// 未显式配置时按 region 推默认域名。
	if s.region != "" {
		return "https://" + s.bucket + ".oss-" + s.region + ".aliyuncs.com"
	}
	return "https://" + s.bucket + ".oss.aliyuncs.com"
}

// PresignUploadPart 实现 storage.PartPresigner（原生 SDK 路径）。
func (s *Store) PresignUploadPart(ctx context.Context, key, uploadID string, partNumber int32, expiry time.Duration) (string, error) {
	if err := s.ready(ctx); err != nil {
		return "", err
	}
	if err := storage.ValidateKey(key); err != nil {
		return "", err
	}
	if uploadID == "" || partNumber < 1 || partNumber > storage.MaxMultipartParts {
		return "", storage.ErrInvalidConfig
	}
	if expiry <= 0 {
		expiry = s.putTTL
	}
	out, err := s.client.Presign(ctx, &alioss.UploadPartRequest{
		Bucket:     alioss.Ptr(s.bucket),
		Key:        alioss.Ptr(key),
		UploadId:   alioss.Ptr(uploadID),
		PartNumber: int32(partNumber),
	}, alioss.PresignExpires(expiry))
	if err != nil {
		return "", mapErr(err)
	}
	return out.URL, nil
}

// ListParts 实现 storage.PartLister；内部翻页取全量。
func (s *Store) ListParts(ctx context.Context, key, uploadID string) ([]storage.UploadedPart, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	if err := storage.ValidateKey(key); err != nil {
		return nil, err
	}
	if uploadID == "" {
		return nil, storage.ErrInvalidConfig
	}

	var (
		parts  []storage.UploadedPart
		marker int32
	)
	for {
		in := &alioss.ListPartsRequest{
			Bucket:           alioss.Ptr(s.bucket),
			Key:              alioss.Ptr(key),
			UploadId:         alioss.Ptr(uploadID),
			MaxParts:         1000,
			PartNumberMarker: int32(marker),
		}
		out, err := s.client.ListParts(ctx, in)
		if err != nil {
			return nil, mapErr(err)
		}
		for _, p := range out.Parts {
			parts = append(parts, storage.UploadedPart{
				PartNumber: int32(p.PartNumber),
				Size:       p.Size,
				ETag:       trimETag(alioss.ToString(p.ETag)),
			})
		}
		if !out.IsTruncated {
			break
		}
		next := int32(out.NextPartNumberMarker)
		if next == 0 || next == marker {
			break
		}
		marker = next
	}
	return parts, nil
}

// Copy 实现 storage.Copier（同桶内复制，服务端完成）。
func (s *Store) Copy(ctx context.Context, srcKey, dstKey string, opts storage.CopyOptions) (storage.ObjectInfo, error) {
	if err := s.ready(ctx); err != nil {
		return storage.ObjectInfo{}, err
	}
	if err := storage.ValidateKey(srcKey); err != nil {
		return storage.ObjectInfo{}, err
	}
	if err := storage.ValidateKey(dstKey); err != nil {
		return storage.ObjectInfo{}, err
	}
	in := &alioss.CopyObjectRequest{
		Bucket:       alioss.Ptr(s.bucket),
		Key:          alioss.Ptr(dstKey),
		SourceBucket: alioss.Ptr(s.bucket),
		SourceKey:    alioss.Ptr(srcKey),
	}
	if opts.Replace || opts.ContentType != "" || len(opts.Metadata) > 0 {
		in.MetadataDirective = alioss.Ptr("REPLACE")
		if opts.ContentType != "" {
			in.ContentType = alioss.Ptr(opts.ContentType)
		}
		if len(opts.Metadata) > 0 {
			in.Metadata = opts.Metadata
		}
	} else {
		in.MetadataDirective = alioss.Ptr("COPY")
	}
	if _, err := s.client.CopyObject(ctx, in); err != nil {
		return storage.ObjectInfo{}, mapErr(err)
	}
	return s.Stat(ctx, dstKey)
}
