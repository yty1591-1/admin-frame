// Package robottunnelclient 是平台进程访问 robot-tunnel 内部接口的客户端。
//
// 形态按 ADR-0021：`/internal/v1/robots/...`，服务身份由
// `X-Service-Identity` 传递。地址与身份走环境变量，与 `configboot` 解析
// `CONFIG_API_URL` / `CONFIG_SERVICE_IDENTITY` 的方式保持一致。
package robottunnelclient

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// URLEnv 是隧道内部接口地址（如 http://robot-tunnel:8091）。
	URLEnv = "ROBOT_TUNNEL_INTERNAL_URL"
	// IdentityEnv 是调用方服务身份；缺省时用本进程的 service 名。
	IdentityEnv = "ROBOT_TUNNEL_SERVICE_IDENTITY"
	// HeadlessEnv 是 headless Service 域名，两跳路由需要按 pod 名拼地址。
	//
	// 显式注入而不是从 URL 里的 Service 名推导：chart 允许覆盖 serviceName，
	// 端口映射也可能调整，字符串替换在多环境里必然错一次。
	HeadlessEnv = "ROBOT_TUNNEL_HEADLESS_HOST"
	// PortEnv 是内部 API 的容器端口，缺省 8091（与探针端口一致）。
	PortEnv = "ROBOT_TUNNEL_INTERNAL_PORT"
	// AffinityEnv 控制读路径是否两跳；缺省 off 等价于直连 Service。
	AffinityEnv = "ROBOT_TUNNEL_AFFINITY"
	// defaultInternalPort 与 chart 的探针端口一致。
	defaultInternalPort = "8091"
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

// Metrics 是调用方进程可选的亲和指标出口；未注入时全部静默。
type Metrics interface {
	// ObserveAffinityPodUnreachable 记录一次「命中但连不上 pod」。
	ObserveAffinityPodUnreachable()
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

// Client 访问隧道内部接口；零值不可用，必须用 New 或 NewFromEnv 构造。
type Client struct {
	baseURL  string
	identity string
	http     *http.Client
	// headlessHost / port 用于按 pod 名拼直连地址；开启亲和时缺失配置必须失败。
	headlessHost string
	port         string
	affinity     bool
	metrics      Metrics
}

// New 构造成员客户端；baseURL 为空表示未配置（Enabled 返回 false）。
func New(baseURL, identity string, httpClient *http.Client) *Client {
	client := &Client{
		baseURL:  strings.TrimRight(strings.TrimSpace(baseURL), "/"),
		identity: strings.TrimSpace(identity),
	}
	if httpClient == nil {
		// ADR-0021 决策 4：等设备 status 的上限 5 s，客户端的等待不得超过它。
		httpClient = &http.Client{Timeout: 5 * time.Second}
	}
	// 不修改调用方共享的 Client；自定义身份头不能随重定向传到其他地址。
	isolated := *httpClient
	isolated.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	transport := isolated.Transport
	if transport == nil {
		transport = http.DefaultTransport
	}
	if standard, ok := transport.(*http.Transport); ok {
		copyTransport := standard.Clone()
		// 幂等头会使 net/http 认为 POST 可重放；使用新连接避免其连接复用重试。
		copyTransport.DisableKeepAlives = true
		isolated.Transport = copyTransport
	}
	client.http = &isolated
	return client
}

// NewFromEnv 从环境变量构造；未配置地址时返回未启用的客户端（非错误）。
func NewFromEnv(service string) *Client {
	identity := strings.TrimSpace(os.Getenv(IdentityEnv))
	if identity == "" {
		identity = strings.TrimSpace(service)
	}
	client := New(os.Getenv(URLEnv), identity, nil)
	client.headlessHost = strings.TrimRight(strings.TrimSpace(os.Getenv(HeadlessEnv)), ".")
	client.port = strings.TrimSpace(os.Getenv(PortEnv))
	if client.port == "" {
		client.port = defaultInternalPort
	}
	client.affinity = strings.EqualFold(strings.TrimSpace(os.Getenv(AffinityEnv)), "on")
	return client
}

// WithAffinity 开启两跳路由；配置缺失或非法会在请求前明确报错。
func (c *Client) WithAffinity(headlessHost, port string) *Client {
	if c == nil {
		return nil
	}
	c.headlessHost = strings.TrimRight(strings.TrimSpace(headlessHost), ".")
	c.port = strings.TrimSpace(port)
	if c.port == "" {
		c.port = defaultInternalPort
	}
	c.affinity = true
	return c
}

// WithMetrics 注入亲和指标出口；传 nil 表示只记日志。
func (c *Client) WithMetrics(m Metrics) *Client {
	if c == nil {
		return nil
	}
	c.metrics = m
	return c
}

// AffinityEnabled 表示读路径是否走两跳。
func (c *Client) AffinityEnabled() bool {
	return c != nil && c.affinity
}

// Validate 检查地址与亲和配置，供进程装配和请求入口共同使用。
func (c *Client) Validate() error {
	if c == nil {
		return fmt.Errorf("%w: nil client", ErrInvalidConfiguration)
	}
	if c.baseURL != "" {
		u, err := url.Parse(c.baseURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
			return fmt.Errorf("%w: internal URL must be an HTTP origin", ErrInvalidConfiguration)
		}
	}
	if c.affinity && (!validDNSName(c.headlessHost) || !validPort(c.port)) {
		return fmt.Errorf("%w: affinity requires a valid headless host and port", ErrInvalidConfiguration)
	}
	return nil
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
	return c.do(ctx, robotID, http.MethodPost, "/internal/v1/robots/"+robotID+"/keys:"+action, nil, nil)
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
	return c.do(ctx, robotID, http.MethodPost, "/internal/v1/robots/"+robotID+"/subscriptions", body, nil)
}

// Unsubscribe 退订；话题名走查询参数，避免 "/" 被当成路径分隔。
func (c *Client) Unsubscribe(ctx context.Context, robotID, topic string) error {
	path := "/internal/v1/robots/" + robotID + "/subscriptions?topic=" + url.QueryEscape(topic)
	return c.do(ctx, robotID, http.MethodDelete, path, nil, nil)
}

// Publish 向设备写话题发布消息。
func (c *Client) Publish(ctx context.Context, robotID, topic string, msg json.RawMessage) error {
	return c.do(ctx, robotID, http.MethodPost, "/internal/v1/robots/"+robotID+"/publish",
		map[string]any{"topic": topic, "msg": msg}, nil)
}

// CallService 调用设备白名单服务。
func (c *Client) CallService(ctx context.Context, robotID, service string, args json.RawMessage) error {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	return c.do(ctx, robotID, http.MethodPost, "/internal/v1/robots/"+robotID+"/services:call",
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
	if err := c.do(ctx, robotID, http.MethodGet, path, nil, &out); err != nil {
		return nil, err
	}
	return out.Samples, nil
}

// SessionSnapshot 是目标副本上的会话排障快照。
type SessionSnapshot struct {
	RobotID            string    `json:"robot_id"`
	Connected          bool      `json:"connected"`
	KeysReady          bool      `json:"keys_ready"`
	KeySetVersion      string    `json:"keyset_version"`
	FirmwareVersion    string    `json:"firmware_version"`
	FirmwareKnown      bool      `json:"firmware_known"`
	ROSProfile         string    `json:"ros_profile"`
	ProfileKnown       bool      `json:"profile_known"`
	ROSDistro          string    `json:"ros_distro"`
	CapabilityRevision string    `json:"capability_revision"`
	GrantedScopes      []string  `json:"granted_scopes"`
	Pod                string    `json:"pod"`
	Routable           bool      `json:"routable"`
	UpdatedAt          time.Time `json:"updated_at"`
}

// Session 读取设备所在副本的会话快照；亲和关闭时仍为 Service 本地视图。
func (c *Client) Session(ctx context.Context, robotID string) (SessionSnapshot, error) {
	var out SessionSnapshot
	err := c.do(ctx, robotID, http.MethodGet, "/internal/v1/robots/"+robotID+"/session", nil, &out)
	return out, err
}

// do 是统一请求入口：两跳解析、构造 JSON、注入身份与幂等键、解析错误信封。
func (c *Client) do(ctx context.Context, robotID, method, path string, body, out any) error {
	if !c.Enabled() {
		return errors.New("robot tunnel client: endpoint not configured")
	}
	if err := c.Validate(); err != nil {
		return err
	}
	if strings.TrimSpace(robotID) == "" || strings.TrimSpace(robotID) != robotID || strings.ContainsAny(robotID, "/\\?#%\r\n\t") || robotID == "." || robotID == ".." {
		return errors.New("robot tunnel client: invalid robot_id")
	}
	bases, err := c.endpoints(ctx, robotID)
	if err != nil {
		return err
	}

	var payload []byte
	if body != nil {
		payload, err = json.Marshal(body)
		if err != nil {
			return fmt.Errorf("robot tunnel client: encode body: %w", err)
		}
	}
	idemKey := ""
	if method != http.MethodGet {
		// 每次逻辑请求独立；DNS/IP 建连回退沿用同一键，不吞掉连续运动指令。
		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			return fmt.Errorf("robot tunnel client: generate idempotency key: %w", err)
		}
		idemKey = hex.EncodeToString(token[:])
	}

	var lastErr error
	for index, base := range bases {
		resp, raw, sendErr := c.send(ctx, base, method, path, payload, idemKey)
		if sendErr != nil {
			lastErr = sendErr
			var requestErr *RequestError
			if !errors.As(sendErr, &requestErr) || !requestErr.BeforeSend {
				return sendErr
			}
			// 仅 DNS/dial 失败且未取得连接可回退；取消/超时不能再尝试。
			if index < len(bases)-1 && ctx.Err() == nil {
				continue
			}
			break
		}
		code, message := decodeError(raw)
		if resp.StatusCode != http.StatusOK || code != 0 {
			return &APIError{Status: resp.StatusCode, Code: code, Message: message}
		}
		if out == nil {
			return nil
		}
		var envelope struct {
			Data json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return &RequestError{Stage: "decode response", ResultUnknown: true, Err: err}
		}
		if len(envelope.Data) == 0 {
			return &RequestError{Stage: "decode response", ResultUnknown: true, Err: errors.New("missing data")}
		}
		if err := json.Unmarshal(envelope.Data, out); err != nil {
			return &RequestError{Stage: "decode data", ResultUnknown: true, Err: err}
		}
		return nil
	}

	if c.AffinityEnabled() && len(bases) > 0 {
		// 命中注册表却连不上：这是「在线但调不到」，与设备离线不是一回事。
		if c.metrics != nil {
			c.metrics.ObserveAffinityPodUnreachable()
		}
		return &APIError{Status: http.StatusConflict, Code: 40900, Message: "affinity_unreachable", Cause: errors.Join(ErrAffinityUnreachable, lastErr)}
	}
	return fmt.Errorf("robot tunnel client: request: %w", lastErr)
}

// send 向单个基地址发起请求。
func (c *Client) send(ctx context.Context, base, method, path string, payload []byte, idemKey string) (*http.Response, []byte, error) {
	var reader io.Reader
	if payload != nil {
		reader = bytes.NewReader(payload)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, reader)
	if err != nil {
		return nil, nil, fmt.Errorf("robot tunnel client: build request: %w", err)
	}
	req.Header.Set("X-Service-Identity", c.identity)
	if payload != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if idemKey != "" {
		req.Header.Set("Idempotency-Key", idemKey)
	}
	var connected, wrote atomic.Bool
	trace := &httptrace.ClientTrace{
		GotConn:      func(httptrace.GotConnInfo) { connected.Store(true) },
		WroteHeaders: func() { wrote.Store(true) },
		WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) },
	}
	req = req.WithContext(httptrace.WithClientTrace(req.Context(), trace))
	// 不向 Transport 提供请求体重建函数，避免内部自动重放写请求。
	req.GetBody = nil
	resp, err := c.http.Do(req)
	if err != nil {
		var dnsErr *net.DNSError
		var opErr *net.OpError
		var netErr net.Error
		timedOut := errors.As(err, &netErr) && netErr.Timeout()
		beforeSend := !connected.Load() && !wrote.Load() && !timedOut && ctx.Err() == nil &&
			(errors.As(err, &dnsErr) || (errors.As(err, &opErr) && opErr.Op == "dial"))
		return nil, nil, &RequestError{Stage: "send", BeforeSend: beforeSend, ResultUnknown: !beforeSend, Err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	const maxResponseBytes = 1 << 20
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if readErr != nil {
		return nil, nil, &RequestError{Stage: "read response", ResultUnknown: true, Err: readErr}
	}
	if len(raw) > maxResponseBytes {
		return nil, nil, &RequestError{Stage: "read response", ResultUnknown: true, Err: errors.New("response exceeds size limit")}
	}
	return resp, raw, nil
}

// endpoints 返回本次请求的候选基地址（按优先级）。
//
// 亲和关闭时只有 Service 地址；开启时先查注册表拿 pod 名，拼 headless DNS，
// 并把注册表里的 pod_ip 作为第二候选——DNS 抖动不该直接打成「设备离线」。
func (c *Client) endpoints(ctx context.Context, robotID string) ([]string, error) {
	if !c.AffinityEnabled() {
		return []string{c.baseURL}, nil
	}
	routing, err := c.route(ctx, robotID)
	if err != nil {
		return nil, err
	}
	if (routing.Pod != "" && !validDNSName(routing.Pod)) ||
		(routing.PodIP != "" && net.ParseIP(routing.PodIP) == nil) ||
		(routing.Pod != "" && len(routing.Pod)+1+len(c.headlessHost) > 253) {
		return nil, ErrInvalidRoute
	}
	bases := affinityBases(routing.Pod, routing.PodIP, c.headlessHost, c.port)
	if len(bases) == 0 {
		return nil, fmt.Errorf("%w: registry returned no pod", ErrInvalidRoute)
	}
	return bases, nil
}

type routeEnvelope struct {
	Code int `json:"code"`
	Data struct {
		Pod   string `json:"pod"`
		PodIP string `json:"pod_ip"`
	} `json:"data"`
}

// route 查询设备所在副本。
//
// 三类失败分别映射：无记录/过期 → 设备离线；50300 → 注册表不可用
// （按可重试处理）；其余 → 原样返回。
func (c *Client) route(ctx context.Context, robotID string) (routeTarget, error) {
	resp, raw, err := c.send(ctx, c.baseURL, http.MethodGet, "/internal/v1/robots/"+robotID+"/route", nil, "")
	if err != nil {
		return routeTarget{}, fmt.Errorf("robot tunnel client: route lookup: %w", err)
	}
	if resp.StatusCode == http.StatusOK {
		var envelope routeEnvelope
		if err := json.Unmarshal(raw, &envelope); err != nil {
			return routeTarget{}, fmt.Errorf("robot tunnel client: decode route: %w", err)
		}
		if envelope.Code != 0 {
			code, message := decodeError(raw)
			return routeTarget{}, &APIError{Status: resp.StatusCode, Code: code, Message: message}
		}
		return routeTarget{Pod: envelope.Data.Pod, PodIP: envelope.Data.PodIP}, nil
	}
	code, message := decodeError(raw)
	switch code {
	case 40900:
		return routeTarget{}, &APIError{Status: resp.StatusCode, Code: code, Message: message}
	case 50300:
		return routeTarget{}, &APIError{Status: resp.StatusCode, Code: code, Message: message, Cause: ErrRegistryUnavailable}
	default:
		return routeTarget{}, &APIError{Status: resp.StatusCode, Code: code, Message: message}
	}
}

// affinityBases 按优先级给出 pod 直连地址。
//
// DNS 在前、IP 在后：DNS 跟随 pod 重建，IP 只是防 DNS 抖动的兜底。
// 两者都拿不到时返回空切片，由调用方报 affinity_unreachable。
func affinityBases(pod, podIP, headlessHost, port string) []string {
	if !validDNSName(headlessHost) || !validPort(port) ||
		(pod != "" && (!validDNSName(pod) || len(pod)+1+len(headlessHost) > 253)) ||
		(podIP != "" && net.ParseIP(podIP) == nil) {
		return nil
	}
	bases := make([]string, 0, 2)
	if pod != "" {
		bases = append(bases, "http://"+net.JoinHostPort(pod+"."+headlessHost, port))
	}
	if podIP != "" {
		bases = append(bases, "http://"+net.JoinHostPort(podIP, port))
	}
	return bases
}

func validPort(port string) bool {
	if port == "" || strings.Trim(port, "0123456789") != "" {
		return false
	}
	n, err := strconv.Atoi(port)
	return err == nil && n > 0 && n <= 65535
}

func validDNSName(host string) bool {
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, ch := range label {
			if (ch < 'a' || ch > 'z') && (ch < '0' || ch > '9') && ch != '-' {
				return false
			}
		}
	}
	return true
}

// routeTarget 是注册表给出的定位结果。
type routeTarget struct {
	Pod   string
	PodIP string
}
