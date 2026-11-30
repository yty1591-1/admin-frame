package domain

import "errors"

var (
	// ErrResourceNotFound 表示资源路径未映射到任何网关能力。
	ErrResourceNotFound = errors.New("robotgateway: resource not found")
	// ErrEntryPointDenied 表示该资源不允许当前接入入口访问。
	ErrEntryPointDenied = errors.New("robotgateway: entry point denied")
	// ErrScopeDenied 表示令牌中未包含资源所需能力。
	ErrScopeDenied = errors.New("robotgateway: scope denied")
)
