package rest

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
)

// maxBodyBytes 文件中心写请求体上限：票据与 complete 载荷很小，4 KiB 足够。
const maxBodyBytes = 4 << 10

// decodeJSON 解析必需请求体：空 body 视为错误；拒绝未知字段。
func decodeJSON(r *http.Request, dst any) error {
	return decodeBody(r, dst, true)
}

// decodeOptionalJSON 解析可选请求体：空 body 视为零值。
func decodeOptionalJSON(r *http.Request, dst any) error {
	return decodeBody(r, dst, false)
}

// decodeBody 统一处理大小限制、未知字段与尾随垃圾。
//
// DisallowUnknownFields 是越权防护：客户端塞 tenant_id / bucket / object_key
// 必须被拒绝，不能静默忽略（docs/design/filestore/filestore.md §4.1）。
func decodeBody(r *http.Request, dst any, required bool) error {
	if r.Body == nil {
		if required {
			return errors.New("request body is required")
		}
		return nil
	}
	decoder := json.NewDecoder(io.LimitReader(r.Body, maxBodyBytes))
	decoder.DisallowUnknownFields()
	err := decoder.Decode(dst)
	if errors.Is(err, io.EOF) {
		if required {
			return errors.New("request body is required")
		}
		return nil
	}
	if err != nil {
		return errors.New("invalid JSON body")
	}
	if decoder.More() {
		return errors.New("unexpected trailing data in body")
	}
	return nil
}
