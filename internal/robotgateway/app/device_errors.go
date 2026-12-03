package app

import (
	"errors"
	"fmt"
)

var (
	// ErrDeviceTimeout 表示等设备 status 应答超时。
	//
	// 超时不等于未执行：帧可能已被设备处理，调用方不得据此自动重发，
	// 只能按会话状态或业务反馈确认（ADR-0021 决策 4）。
	ErrDeviceTimeout = errors.New("robotgateway: device response timeout")
	// ErrActionOutcomeUnknown 表示控制帧可能已执行，但平台没有收到确认。
	ErrActionOutcomeUnknown = errors.New("robotgateway: control action outcome unknown")
	// ErrScopeDenied 表示平台侧前置判定：授权不含所需能力位。
	ErrScopeDenied = errors.New("robotgateway: scope denied")
	// ErrResourceNotFound 表示资源不在设备清单或平台资源映射内。
	ErrResourceNotFound = errors.New("robotgateway: resource not found")
)

// DeviceRejectError 表示设备以 status{code} 拒绝了请求。
//
// 放在 app 层而不是隧道层：内部 API 与管理面都要按设备失败码分流处置，
// 两边都依赖 transport/tunnel 会形成不必要的传输层耦合。
type DeviceRejectError struct {
	// Op 是被拒绝的业务帧类型。
	Op string
	// Code 是设备侧的稳定失败码（deny_scope / not_found / mode_locked 等）。
	Code string
	// Message 是设备侧的人类可读文本，仅供排障，不参与判定。
	Message string
}

// Error 实现 error。
func (e *DeviceRejectError) Error() string {
	if e.Message == "" {
		return fmt.Sprintf("robotgateway: %s rejected by device: %s", e.Op, e.Code)
	}
	return fmt.Sprintf("robotgateway: %s rejected by device: %s (%s)", e.Op, e.Code, e.Message)
}
