package cos

import (
	"context"
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // 腾讯云 COS PostObject 协议规定用 HMAC-SHA1，无法替换
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"time"

	tencentcos "github.com/tencentyun/cos-go-sdk-v5"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

// cosPostPolicyDoc 是 COS PostObject 的 policy 文档。
type cosPostPolicyDoc struct {
	Expiration string `json:"expiration"`
	Conditions []any  `json:"conditions"`
}

// SignPostPolicy 实现 storage.PostPolicySigner（原生 SDK 路径）。
//
// cos-go-sdk-v5 不提供 PostObject 策略签名 API，这里按官方协议自行构造：
//
//	policy    = base64(JSON{expiration, conditions})
//	signature = hex( HMAC-SHA1(secretKey, policy) )
//
// 表单需同时提交 q-sign-algorithm=sha1、q-ak、q-key-time、q-signature。
// 这是纯计算，无网络往返，可用固定 AK/SK 与官方示例比对。
func (s *Store) SignPostPolicy(ctx context.Context, key string, opts storage.PostPolicyOptions) (storage.PostPolicy, error) {
	if err := s.ready(ctx); err != nil {
		return storage.PostPolicy{}, err
	}
	if err := storage.ValidateKey(key); err != nil {
		return storage.PostPolicy{}, err
	}
	if s.ak == "" || s.sk == "" {
		return storage.PostPolicy{}, fmt.Errorf("%w: cos post policy requires access_key and secret_key", storage.ErrInvalidConfig)
	}
	expiry := opts.Expiry
	if expiry <= 0 {
		expiry = s.putTTL
	}
	if expiry <= 0 {
		return storage.PostPolicy{}, storage.ErrInvalidConfig
	}
	now := time.Now().UTC()
	expiresAt := now.Add(expiry)

	ct := opts.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}

	conditions := make([]any, 0, 4)
	conditions = append(conditions,
		map[string]string{"bucket": s.bucket},
		map[string]string{"key": key},
		map[string]string{"Content-Type": ct},
	)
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
		conditions = append(conditions, map[string]string{"x-cos-meta-" + k: opts.Metadata[k]})
	}

	raw, err := json.Marshal(cosPostPolicyDoc{
		Expiration: expiresAt.Format(time.RFC3339),
		Conditions: conditions,
	})
	if err != nil {
		return storage.PostPolicy{}, err
	}
	policy := base64.StdEncoding.EncodeToString(raw)

	mac := hmac.New(sha1.New, []byte(s.sk))
	mac.Write([]byte(policy))
	signature := hex.EncodeToString(mac.Sum(nil))

	// q-key-time 是「签名有效期」区间，格式 keyTimeStart;keyTimeEnd（Unix 秒）。
	keyTime := strconv.FormatInt(now.Unix(), 10) + ";" + strconv.FormatInt(expiresAt.Unix(), 10)

	fields := map[string]string{
		"key":                   key,
		"policy":                policy,
		"q-sign-algorithm":      "sha1",
		"q-ak":                  s.ak,
		"q-key-time":            keyTime,
		"q-signature":           signature,
		"Content-Type":          ct,
		"success_action_status": "200",
	}
	for k, v := range opts.Metadata {
		fields["x-cos-meta-"+k] = v
	}

	return storage.PostPolicy{
		URL:       s.postURL(),
		Fields:    fields,
		FileField: "file",
		ExpiresAt: expiresAt,
	}, nil
}

// postURL 返回 PostObject 的表单提交地址（bucket 根）。
func (s *Store) postURL() string {
	if s.client != nil && s.client.BaseURL != nil && s.client.BaseURL.BucketURL != nil {
		return s.client.BaseURL.BucketURL.String()
	}
	return "https://" + s.bucket + ".cos." + s.region + ".myqcloud.com"
}

// PresignUploadPart 实现 storage.PartPresigner（原生 SDK 路径）。
//
// COS 的分片直传 URL 用通用预签名：PUT 到对象路径并带 partNumber 与 uploadId。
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
	q := url.Values{}
	q.Set("partNumber", strconv.Itoa(int(partNumber)))
	q.Set("uploadId", uploadID)
	u, err := s.client.Object.GetPresignedURL(ctx, "PUT", key, s.ak, s.sk, expiry,
		&tencentcos.PresignedURLOptions{Query: &q})
	if err != nil {
		return "", mapErr(err)
	}
	return u.String(), nil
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
		marker = "0"
	)
	for {
		opt := &tencentcos.ObjectListPartsOptions{MaxParts: "1000"}
		if marker != "" && marker != "0" {
			opt.PartNumberMarker = marker
		}
		out, _, err := s.client.Object.ListParts(ctx, key, uploadID, opt)
		if err != nil {
			return nil, mapErr(err)
		}
		for _, p := range out.Parts {
			if p.PartNumber < 1 || p.PartNumber > math.MaxInt32 {
				return nil, fmt.Errorf("cos: invalid part number %d", p.PartNumber)
			}
			parts = append(parts, storage.UploadedPart{
				PartNumber: int32(p.PartNumber),
				Size:       p.Size,
				ETag:       trimETag(p.ETag),
			})
		}
		if !out.IsTruncated {
			break
		}
		next := out.NextPartNumberMarker
		if next == "" || next == marker {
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
	sourceURL := s.bucket + ".cos." + s.region + ".myqcloud.com/" + srcKey
	copyOpt := &tencentcos.ObjectCopyOptions{}
	if opts.Replace || opts.ContentType != "" || len(opts.Metadata) > 0 {
		header := &tencentcos.ObjectCopyHeaderOptions{}
		if opts.ContentType != "" {
			header.ContentType = opts.ContentType
		}
		if len(opts.Metadata) > 0 {
			header.XCosMetaXXX = metaHeader(opts.Metadata)
		}
		copyOpt.ObjectCopyHeaderOptions = header
	}
	if _, _, err := s.client.Object.Copy(ctx, dstKey, sourceURL, copyOpt); err != nil {
		return storage.ObjectInfo{}, mapErr(err)
	}
	return s.Stat(ctx, dstKey)
}
