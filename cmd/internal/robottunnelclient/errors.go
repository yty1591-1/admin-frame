package robottunnelclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var (
	// ErrSessionUnavailable 表示设备当前没有在线隧道会话（业务码 40900）。
	ErrSessionUnavailable = errors.New("robot tunnel client: session unavailable")
	// ErrScopeDenied 表示设备或平台侧判定授权不足（业务码 40300）。
	ErrScopeDenied = errors.New("robot tunnel client: scope denied")
	// ErrResourceNotFound 表示资源不在设备清单内（业务码 40400）。
	ErrResourceNotFound = errors.New("robot tunnel client: resource not found")
	// ErrQuotaExceeded 表示设备配额超限（业务码 42900）。
	ErrQuotaExceeded = errors.New("robot tunnel client: quota exceeded")
	// ErrDeviceTimeout 表示等设备应答超时（业务码 50300，结果未知）。
	ErrDeviceTimeout = errors.New("robot tunnel client: device response timeout")
	// ErrRegistryUnavailable 表示会话注册表不可用（路由查询返回 50300）。
	//
	// 与 ErrDeviceTimeout 分开：同样是 50300，但一个表示「设备没答」，
	// 一个表示「查不到设备在哪」，运维处置完全不同。
	ErrRegistryUnavailable = errors.New("robot tunnel client: session registry unavailable")
	// ErrAffinityUnreachable 表示注册表命中但目标 pod 连不上。
	//
	// 设备在线、平台调不到，是第三种故障；不复用 ErrSessionUnavailable，
	// 否则会被当成「设备离线」去查设备（ADR-0023 §5）。
	ErrAffinityUnreachable = errors.New("robot tunnel client: target pod unreachable (affinity_unreachable)")
	// ErrOutcomeUnknown 表示请求可能已执行，禁止自动重发。
	ErrOutcomeUnknown = errors.New("robot tunnel client: request outcome unknown")
	// ErrInvalidConfiguration 表示开启亲和但未提供合法路由配置。
	ErrInvalidConfiguration = errors.New("robot tunnel client: invalid configuration")
	// ErrInvalidRoute 表示注册表包含不可信的路由地址。
	ErrInvalidRoute = errors.New("robot tunnel client: invalid route")
)

// RequestError 保留失败阶段与原始原因，区分未建立连接和执行结果未知。
type RequestError struct {
	Stage         string
	ResultUnknown bool
	BeforeSend    bool
	Err           error
}

func (e *RequestError) Error() string {
	return fmt.Sprintf("robot tunnel client: %s (result_unknown=%t): %v", e.Stage, e.ResultUnknown, e.Err)
}

func (e *RequestError) Unwrap() error { return e.Err }

// Is 标记执行结果未知，供调用方避免自动重发。
func (e *RequestError) Is(target error) bool {
	return target == ErrOutcomeUnknown && e.ResultUnknown
}

// APIError 是隧道内部 API 返回的稳定业务错误。
//
// 用它而不是复用 app 层哨兵：客户端不引入机器人网关的内部包，
// 调用方靠 errors.Is 匹配本包哨兵即可分流处置。
type APIError struct {
	// Status 是 HTTP 状态码。
	Status int
	// Code 是信封业务码。
	Code int
	// Message 是服务端文案（含设备失败码，便于排障）。
	Message string
	// Cause 区分同码不同阶段的错误，避免亲和故障被误判为设备离线。
	Cause error
}

// Error 实现 error。
func (e *APIError) Error() string {
	return fmt.Sprintf("robot tunnel client: status=%d code=%d message=%s", e.Status, e.Code, e.Message)
}

func (e *APIError) Unwrap() error { return e.Cause }

// Is 让 errors.Is 按业务码匹配本包哨兵。
func (e *APIError) Is(target error) bool {
	if e.Cause != nil {
		return errors.Is(e.Cause, target)
	}
	switch target {
	case ErrSessionUnavailable:
		return e.Code == 40900
	case ErrScopeDenied:
		return e.Code == 40300
	case ErrResourceNotFound:
		return e.Code == 40400
	case ErrQuotaExceeded:
		return e.Code == 42900
	case ErrDeviceTimeout:
		return e.Code == 50300
	}
	return false
}

// SessionUnavailable 供调用方在不导入本包的情况下按接口判断设备离线。
func (e *APIError) SessionUnavailable() bool { return errors.Is(e, ErrSessionUnavailable) }

type errorEnvelope struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func decodeError(body []byte) (code int, message string) {
	var env errorEnvelope
	if err := json.Unmarshal(body, &env); err != nil {
		return 0, strings.TrimSpace(string(body))
	}
	return env.Code, env.Message
}
