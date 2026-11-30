package domain

import "errors"

var (
	ErrResourceNotFound = errors.New("robotgateway: resource not found")
	ErrEntryPointDenied = errors.New("robotgateway: entry point denied")
	ErrScopeDenied      = errors.New("robotgateway: scope denied")
)
