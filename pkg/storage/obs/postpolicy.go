package obs

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	hwobs "github.com/huaweicloud/huaweicloud-sdk-go-obs/obs"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

// SignPostPolicy 实现 storage.PostPolicySigner（原生 SDK 路径）。
//
// OBS SDK 提供 CreateBrowserBasedSignature，专用于浏览器表单直传，
// 其 RangeParams 即 content-length-range，因此无需自建签名。
// 这是三家国内厂商里唯一有官方 PostObject 签名的（OSS / COS 需自建）。
func (s *Store) SignPostPolicy(ctx context.Context, key string, opts storage.PostPolicyOptions) (storage.PostPolicy, error) {
	if err := s.ready(ctx); err != nil {
		return storage.PostPolicy{}, err
	}
	if err := storage.ValidateKey(key); err != nil {
		return storage.PostPolicy{}, err
	}
	expiry := opts.Expiry
	if expiry <= 0 {
		expiry = s.putTTL
	}
	if expiry <= 0 {
		return storage.PostPolicy{}, storage.ErrInvalidConfig
	}

	ct := opts.ContentType
	if ct == "" {
		ct = "application/octet-stream"
	}

	formParams := map[string]string{"Content-Type": ct}
	for k, v := range opts.Metadata {
		formParams["x-obs-meta-"+k] = v
	}
	var ranges []hwobs.ConditionRange
	if opts.MaxBytes > 0 {
		minBytes := opts.MinBytes
		if minBytes < 0 {
			minBytes = 0
		}
		ranges = append(ranges, hwobs.ConditionRange{
			RangeName: "content-length-range",
			Lower:     minBytes,
			Upper:     opts.MaxBytes,
		})
	}

	out, err := s.client.CreateBrowserBasedSignature(&hwobs.CreateBrowserBasedSignatureInput{
		Bucket:      s.bucket,
		Key:         key,
		Expires:     int(expiry.Seconds()),
		FormParams:  formParams,
		RangeParams: ranges,
	})
	if err != nil {
		return storage.PostPolicy{}, mapErr(err)
	}

	fields := map[string]string{
		"key":    key,
		"policy": out.Policy,
	}
	if out.Algorithm != "" {
		fields["x-amz-algorithm"] = out.Algorithm
	}
	if out.Credential != "" {
		fields["x-amz-credential"] = out.Credential
	}
	if out.Date != "" {
		fields["x-amz-date"] = out.Date
	}
	if out.Signature != "" {
		fields["x-amz-signature"] = out.Signature
	}
	// V2 签名（非 V4）时没有上述三项，改由 policy+AccessKeyId 表达，见 OBS 文档。
	for k, v := range formParams {
		fields[k] = v
	}

	return storage.PostPolicy{
		URL:       s.postURL(),
		Fields:    fields,
		FileField: "file",
		ExpiresAt: time.Now().Add(expiry).UTC(),
	}, nil
}

// postURL 返回 PostObject 的表单提交地址（bucket 根）。
func (s *Store) postURL() string {
	if s.endpoint != "" {
		return s.endpoint
	}
	return "https://" + s.bucket + ".obs." + s.region + ".myhuaweicloud.com"
}

// PresignUploadPart 实现 storage.PartPresigner。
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
	out, err := s.client.CreateSignedUrl(&hwobs.CreateSignedUrlInput{
		Method:  hwobs.HttpMethodPut,
		Bucket:  s.bucket,
		Key:     key,
		Expires: int(expiry.Seconds()),
		QueryParams: map[string]string{
			"partNumber": strconv.Itoa(int(partNumber)),
			"uploadId":   uploadID,
		},
	})
	if err != nil {
		return "", mapErr(err)
	}
	return out.SignedUrl, nil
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
		marker int
	)
	for {
		in := &hwobs.ListPartsInput{}
		in.Bucket = s.bucket
		in.Key = key
		in.UploadId = uploadID
		in.MaxParts = 1000
		if marker > 0 {
			in.PartNumberMarker = marker
		}
		out, err := s.client.ListParts(in)
		if err != nil {
			return nil, mapErr(err)
		}
		for _, p := range out.Parts {
			if p.PartNumber < 1 || p.PartNumber > math.MaxInt32 {
				return nil, fmt.Errorf("obs: invalid part number %d", p.PartNumber)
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
	in := &hwobs.CopyObjectInput{}
	in.Bucket = s.bucket
	in.Key = dstKey
	in.CopySourceBucket = s.bucket
	in.CopySourceKey = srcKey
	if opts.Replace || opts.ContentType != "" || len(opts.Metadata) > 0 {
		in.MetadataDirective = hwobs.ReplaceMetadata
		if opts.ContentType != "" {
			in.ContentType = opts.ContentType
		}
		if len(opts.Metadata) > 0 {
			in.Metadata = opts.Metadata
		}
	} else {
		in.MetadataDirective = hwobs.CopyMetadata
	}
	if _, err := s.client.CopyObject(in); err != nil {
		return storage.ObjectInfo{}, mapErr(err)
	}
	return s.Stat(ctx, dstKey)
}
