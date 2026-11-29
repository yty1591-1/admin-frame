package s3

import (
	"context"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"

	"github.com/admin-frame/admin-frame/pkg/storage"
)

// SignPostPolicy 实现 storage.PostPolicySigner。
//
// 用 aws-sdk-go-v2 的 PresignPostObject：它把 content-length-range 等条件
// 编码进 policy 文档后整体签名，因此超限请求在对象存储侧就被拒绝，
// 不会产生任何流量落盘。这是 PresignPut 无法提供的能力。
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

	conditions := make([]any, 0, 4)
	// Content-Type 必须作为精确匹配条件：否则客户端可绕过表单声明的类型。
	conditions = append(conditions, map[string]string{"Content-Type": ct})
	if opts.MaxBytes > 0 {
		minBytes := opts.MinBytes
		if minBytes < 0 {
			minBytes = 0
		}
		conditions = append(conditions, []any{"content-length-range", minBytes, opts.MaxBytes})
	}
	for k, v := range opts.Metadata {
		conditions = append(conditions, map[string]string{"x-amz-meta-" + k: v})
	}

	out, err := s.presign.PresignPostObject(ctx, &s3.PutObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(key),
		ContentType: aws.String(ct),
	}, func(o *s3.PresignPostOptions) {
		o.Expires = expiry
		o.Conditions = conditions
	})
	if err != nil {
		return storage.PostPolicy{}, err
	}

	fields := make(map[string]string, len(out.Values)+1)
	for k, v := range out.Values {
		fields[k] = v
	}
	// SDK 已写入 key，但显式兜底一次：key 是 policy 的一部分，缺失会静默写到错误位置。
	if fields["key"] == "" {
		fields["key"] = key
	}

	return storage.PostPolicy{
		URL:       out.URL,
		Fields:    fields,
		FileField: "file",
		ExpiresAt: time.Now().Add(expiry).UTC(),
	}, nil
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
	out, err := s.presign.PresignUploadPart(ctx, &s3.UploadPartInput{
		Bucket:     aws.String(s.bucket),
		Key:        aws.String(key),
		UploadId:   aws.String(uploadID),
		PartNumber: aws.Int32(partNumber),
	}, s3.WithPresignExpires(expiry))
	if err != nil {
		return "", err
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
		parts   []storage.UploadedPart
		marker  *string
		maxPage = int32(1000)
	)
	for {
		in := &s3.ListPartsInput{
			Bucket:           aws.String(s.bucket),
			Key:              aws.String(key),
			UploadId:         aws.String(uploadID),
			MaxParts:         aws.Int32(maxPage),
			PartNumberMarker: marker,
		}
		out, err := s.client.ListParts(ctx, in)
		if err != nil {
			return nil, mapErr(err)
		}
		for _, p := range out.Parts {
			parts = append(parts, storage.UploadedPart{
				PartNumber: aws.ToInt32(p.PartNumber),
				Size:       aws.ToInt64(p.Size),
				ETag:       trimETag(aws.ToString(p.ETag)),
			})
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		next := aws.ToString(out.NextPartNumberMarker)
		if next == "" {
			break
		}
		marker = aws.String(next)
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

	in := &s3.CopyObjectInput{
		Bucket:     aws.String(s.bucket),
		Key:        aws.String(dstKey),
		CopySource: aws.String(s.bucket + "/" + srcKey),
	}
	if opts.Replace || opts.ContentType != "" || len(opts.Metadata) > 0 {
		in.MetadataDirective = types.MetadataDirectiveReplace
		if opts.ContentType != "" {
			in.ContentType = aws.String(opts.ContentType)
		}
		if len(opts.Metadata) > 0 {
			in.Metadata = opts.Metadata
		}
	} else {
		in.MetadataDirective = types.MetadataDirectiveCopy
	}
	if _, err := s.client.CopyObject(ctx, in); err != nil {
		return storage.ObjectInfo{}, mapErr(err)
	}
	return s.Stat(ctx, dstKey)
}
