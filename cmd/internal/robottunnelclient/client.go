// Package robottunnelclient 是平台进程访问 robot-tunnel 内部接口的客户端。
//
// 形态按 ADR-0021：`/internal/v1/robots/...`，服务身份由
// `X-Service-Identity` 传递。地址与身份走环境变量，与 `configboot` 解析
// `CONFIG_API_URL` / `CONFIG_SERVICE_IDENTITY` 的方式保持一致。
package robottunnelclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	// URLEnv 是隧道内部接口地址（如 http://robot-tunnel:8091）。
	URLEnv = "ROBOT_TUNNEL_INTERNAL_URL"
	// IdentityEnv 是调用方服务身份；缺省时用本进程的 service 名。
	IdentityEnv = "ROBOT_TUNNEL_SERVICE_IDENTITY"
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
)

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
}

// Error 实现 error。
func (e *APIError) Error() string {
	return fmt.Sprintf("robot tunnel client: status=%d code=%d message=%s", e.Status, e.Code, e.Message)
}

// Is 让 errors.Is 按业务码匹配本包哨兵。
func (e *APIError) Is(target error) bool {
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
func (e *APIError) SessionUnavailable() bool { return e.Code == 40900 }

// Client 访问隧道内部接口；零值不可用，必须用 New 或 NewFromEnv 构造。
type Client struct {
	baseURL  string
	identity string
	http     *http.Client
	now      func() time.Time
}

// New 构造成员客户端；baseURL 为空表示未配置（Enabled 返回 false）。
func New(baseURL, identity string, httpClient *http.Client) *Client {
	client := &Client{
		baseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		identity: strings.TrimSpace(identity),
		http:     httpClient,
		now:      time.Now,
	}
	if client.http == nil {
		// ADR-0021 决策 4：等设备 status 的上限 5 s，客户端的等待不得超过它。
		client.http = &http.Client{Timeout: 5 * time.Second}
	}
	return client
}

// NewFromEnv 从环境变量构造；未配置地址时返回未启用的客户端（非错误）。
func NewFromEnv(service string) *Client {
	identity := strings.TrimSpace(os.Getenv(IdentityEnv))
	if identity == "" {
		identity = strings.TrimSpace(service)
	}
	return New(os.Getenv(URLEnv), identity, nil)
}

// Enabled 表示是否配置了隧道地址；未配置时调用方应跳过下发并记录原因。
func (c *Client) Enabled() bool {
	return c != nil && c.baseURL != ""
}

// RevokeKeys 请求隧道下发 auth.revoke_keys。
func (c *Client) RevokeKeys(ctx context.Context, robotID string) error {
	return c.post(ctx, robotID, "revoke")
}

// ProvisionKeys 请求隧道重新下发 auth.keys。
func (c *Client) ProvisionKeys(ctx context.Context, robotID string) error {
	return c.post(ctx, robotID, "provision")
}

func (c *Client) post(ctx context.Context, robotID, action string) error {
	if !c.Enabled() {
		return errors.New("robot tunnel client: endpoint not configured")
	}
	robotID = strings.TrimSpace(robotID)
	if robotID == "" {
		return errors.New("robot tunnel client: robot_id required")
	}
	endpoint := fmt.Sprintf("%s/internal/v1/robots/%s/keys:%s", c.baseURL, robotID, action)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(nil))
	if err != nil {
		return fmt.Errorf("robot tunnel client: build request: %w", err)
	}
	req.Header.Set("X-Service-Identity", c.identity)
	// 30 秒分桶的幂等键：管理员双击落在同一桶内只下发一次；隔一会儿再点属于
	// 新的意图，应当真正执行。吊销/重下发本身是状态覆盖操作，重复无副作用。
	req.Header.Set("Idempotency-Key", robotID+":"+action+":"+strconv.FormatInt(c.now().Unix()/30, 10))

	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("robot tunnel client: dispatch: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))

	if resp.StatusCode == http.StatusOK {
		return nil
	}
	code, message := decodeError(body)
	return &APIError{Status: resp.StatusCode, Code: code, Message: message}
}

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

// Subscribe 订阅只读话题；throttleMs 为 0 表示用设备默认节流。
func (c *Client) Subscribe(ctx context.Context, robotID, topic string, throttleMs int) error {
	body := map[string]any{"topic": topic}
	if throttleMs > 0 {
		body["throttle_ms"] = throttleMs
	}
	return c.do(ctx, http.MethodPost, "/internal/v1/robots/"+robotID+"/subscriptions", body, nil)
}

// Unsubscribe 退订；话题名走查询参数，避免 "/" 被当成路径分隔。
func (c *Client) Unsubscribe(ctx context.Context, robotID, topic string) error {
	path := "/internal/v1/robots/" + robotID + "/subscriptions?topic=" + url.QueryEscape(topic)
	return c.do(ctx, http.MethodDelete, path, nil, nil)
}

// Publish 向设备写话题发布消息。
func (c *Client) Publish(ctx context.Context, robotID, topic string, msg json.RawMessage) error {
	return c.do(ctx, http.MethodPost, "/internal/v1/robots/"+robotID+"/publish",
		map[string]any{"topic": topic, "msg": msg}, nil)
}

// CallService 调用设备白名单服务。
func (c *Client) CallService(ctx context.Context, robotID, service string, args json.RawMessage) error {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	return c.do(ctx, http.MethodPost, "/internal/v1/robots/"+robotID+"/services:call",
		map[string]any{"service": service, "args": args}, nil)
}

// TelemetrySample 是遥测最新值。
type TelemetrySample struct {
	// Topic 是话题名。
	Topic string `json:"topic"`
	// Msg 是载荷原文。
	Msg json.RawMessage `json:"msg"`
	// ReceivedAgeMs 是平台侧投递龄期，区别于设备侧样本龄期 age_ms。
	ReceivedAgeMs int64 `json:"received_age_ms"`
}

// Telemetry 读取本副本的遥测最新值；topics 为空表示全部。
func (c *Client) Telemetry(ctx context.Context, robotID string, topics []string) ([]TelemetrySample, error) {
	path := "/internal/v1/robots/" + robotID + "/telemetry"
	if len(topics) > 0 {
		path += "?topics=" + url.QueryEscape(strings.Join(topics, ","))
	}
	var out struct {
		Samples []TelemetrySample `json:"samples"`
	}
	if err := c.do(ctx, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Samples, nil
}

// do 是数据面统一请求入口：构造 JSON、注入身份与幂等键、解析错误信封。
func (c *Client) do(ctx context.Context, method, path string, body, out any) error {
	if !c.Enabled() {
		return errors.New("robot tunnel client: endpoint not configured")
	}
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("robot tunnel client: encode body: %w", err)
		}
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return fmt.Errorf("robot tunnel client: build request: %w", err)
	}
	req.Header.Set("X-Service-Identity", c.identity)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Idempotency-Key", fmt.Sprintf("%s:%d", path, c.now().Unix()/30))
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("robot tunnel client: request: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		code, message := decodeError(raw)
		return &APIError{Status: resp.StatusCode, Code: code, Message: message}
	}
	if out == nil {
		return nil
	}
	var envelope struct {
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || len(envelope.Data) == 0 {
		return nil
	}
	return json.Unmarshal(envelope.Data, out)
}
