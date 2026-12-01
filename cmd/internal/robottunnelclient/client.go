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

// ErrSessionUnavailable 表示设备当前没有在线隧道会话（业务码 40900）。
var ErrSessionUnavailable = errors.New("robot tunnel client: session unavailable")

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
	if resp.StatusCode == http.StatusConflict {
		return fmt.Errorf("%w: %s", ErrSessionUnavailable, message)
	}
	return fmt.Errorf("robot tunnel client: dispatch failed: status=%d code=%d message=%s", resp.StatusCode, code, message)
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
