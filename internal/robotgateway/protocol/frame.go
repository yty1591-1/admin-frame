package protocol

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
)

var (
	// ErrMalformedFrame 表示帧不是合法 JSON 对象（含顶层非对象）。
	ErrMalformedFrame = errors.New("robotgateway protocol: malformed frame")
	// ErrMissingOp 表示帧缺少可用的 op 字段。
	ErrMissingOp = errors.New("robotgateway protocol: missing op")
)

// Envelope 是入站帧的 op 与其完整原始载荷。
//
// 保留原始载荷而不是解成结构体：同一行走不同分支时按需二次解析，
// 避免为 20 多种 op 造一个巨型联合结构体，也避免未知键被静默丢弃。
type Envelope struct {
	// Op 是帧类型，两侧都按它分派。
	Op string
	// Payload 是去除首尾空白后的原始帧（仍含 op 字段）。
	Payload json.RawMessage
}

// ParseEnvelope 解析入站帧的 op。
//
// 未知 op 不在此报错：分派层要按契约回 status{code:"unsupported_op"} 并保持会话，
// 属于业务判定而非格式错误。
func ParseEnvelope(line []byte) (Envelope, error) {
	trimmed := bytes.TrimSpace(line)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return Envelope{}, ErrMalformedFrame
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return Envelope{}, ErrMalformedFrame
	}
	raw, ok := fields["op"]
	if !ok {
		return Envelope{}, ErrMissingOp
	}
	var op string
	if err := json.Unmarshal(raw, &op); err != nil {
		return Envelope{}, ErrMissingOp
	}
	op = strings.TrimSpace(op)
	if op == "" {
		return Envelope{}, ErrMissingOp
	}
	return Envelope{Op: op, Payload: trimmed}, nil
}

// Ping 是设备心跳帧。
type Ping struct {
	// TsMs 是设备侧毫秒时间戳；缺失时为空，平台回填收到时刻。
	TsMs *int64 `json:"ts_ms"`
}

// ParsePing 解析 ping 帧；ts_ms 缺失或非整数时按「未提供」处理。
func ParsePing(payload []byte) Ping {
	var ping Ping
	if err := json.Unmarshal(payload, &ping); err != nil {
		return Ping{}
	}
	return ping
}

// StatusLevel 是 status 帧的 level 取值。
type StatusLevel string

// status 帧的两种 level。
const (
	// StatusInfo 表示业务成功。
	StatusInfo StatusLevel = "info"
	// StatusError 表示业务失败，此时 code 必填。
	StatusError StatusLevel = "error"
)

// Status 是设备回给平台的业务应答。
type Status struct {
	// Level 成功为 info，失败为 error。
	Level string
	// Code 是稳定失败码，仅失败时出现。
	Code string
	// Msg 是人类可读文本，不参与判定。
	Msg string
	// ID 回显平台请求 id，平台未带则省略。
	ID string
	// HasData 表示成功应答携带 data。
	HasData bool
}

type statusInboundFrame struct {
	Level string          `json:"level"`
	Code  string          `json:"code"`
	Msg   string          `json:"msg"`
	ID    string          `json:"id"`
	Data  json.RawMessage `json:"data"`
}

// ParseStatus 解析设备侧 status 帧。
func ParseStatus(payload []byte) (Status, error) {
	var frame statusInboundFrame
	if err := json.Unmarshal(payload, &frame); err != nil {
		return Status{}, ErrMalformedFrame
	}
	return Status{
		Level:   strings.TrimSpace(frame.Level),
		Code:    strings.TrimSpace(frame.Code),
		Msg:     strings.TrimSpace(frame.Msg),
		ID:      strings.TrimSpace(frame.ID),
		HasData: len(frame.Data) > 0 && string(frame.Data) != "null",
	}, nil
}

// Succeeded 判断应答是否为成功。
//
// 只认 level=="info" 且无 code：契约里 code 仅在 error 出现，
// 把「带 code 的 info」当成功会让失败回执被误判成激活回执。
func (s Status) Succeeded() bool {
	return s.Level == string(StatusInfo) && s.Code == ""
}

// StatusReply 是平台回给设备的 status 帧（隧道层与业务层共用）。
type StatusReply struct {
	// Level 只能是 info 或 error。
	Level StatusLevel `json:"level"`
	// Msg 是固定短语，供设备侧日志与排障，不参与判定。
	Msg string `json:"msg"`
	// Code 是稳定失败码，成功时省略。
	Code string `json:"code,omitempty"`
	// ID 回显平台请求 id，没有则省略。
	ID string `json:"id,omitempty"`
}

type statusOutboundFrame struct {
	Op string `json:"op"`
	StatusReply
}

// EncodeStatusReply 把 status 应答渲染为紧凑单行 JSON（不含换行符）。
func EncodeStatusReply(reply StatusReply) ([]byte, error) {
	if reply.Level != StatusInfo && reply.Level != StatusError {
		return nil, errors.New("robotgateway protocol: invalid status level")
	}
	return json.Marshal(statusOutboundFrame{Op: "status", StatusReply: reply})
}

// EncodePong 渲染 pong 帧，ts_ms 原样回填设备上报值。
func EncodePong(tsMs int64) ([]byte, error) {
	return json.Marshal(struct {
		Op   string `json:"op"`
		TsMs int64  `json:"ts_ms"`
	}{Op: "pong", TsMs: tsMs})
}

// EncodeCapabilityAck 渲染 capability_ack。
//
// granted 为空时必须输出 `[]` 而不是 `null`：契约 §5.4 规定
// `granted` 缺失会被设备判为 `unsupported_op`，空数组才是「全部吊销」。
func EncodeCapabilityAck(revision string, granted []string) ([]byte, error) {
	if granted == nil {
		granted = []string{}
	}
	frame := struct {
		Op       string   `json:"op"`
		Revision string   `json:"revision,omitempty"`
		Granted  []string `json:"granted"`
	}{Op: "capability_ack", Revision: revision, Granted: granted}
	return json.Marshal(frame)
}

// EncodeRevokeKeys 渲染平台发起的 auth.revoke_keys 帧。
func EncodeRevokeKeys() ([]byte, error) {
	return json.Marshal(struct {
		Op string `json:"op"`
	}{Op: "auth.revoke_keys"})
}

// EncodeSubscribe 渲染订阅帧。
//
// throttle_rate 单位为毫秒，设备侧下限由设备配置决定（默认 100ms）；
// 平台传 0 表示用设备默认，不做二次换算。
func EncodeSubscribe(id, topic string, throttleMs int) ([]byte, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(topic) == "" {
		return nil, errors.New("robotgateway protocol: subscribe requires id and topic")
	}
	frame := struct {
		Op           string `json:"op"`
		ID           string `json:"id"`
		Topic        string `json:"topic"`
		ThrottleRate int    `json:"throttle_rate,omitempty"`
	}{Op: "subscribe", ID: id, Topic: topic, ThrottleRate: throttleMs}
	return json.Marshal(frame)
}

// EncodeUnsubscribe 渲染退订帧。
func EncodeUnsubscribe(id, topic string) ([]byte, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(topic) == "" {
		return nil, errors.New("robotgateway protocol: unsubscribe requires id and topic")
	}
	return json.Marshal(struct {
		Op    string `json:"op"`
		ID    string `json:"id"`
		Topic string `json:"topic"`
	}{Op: "unsubscribe", ID: id, Topic: topic})
}

// EncodePublish 渲染发布帧；msg 必须是 JSON 对象（契约 §7.7）。
func EncodePublish(id, topic string, msg json.RawMessage) ([]byte, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(topic) == "" {
		return nil, errors.New("robotgateway protocol: publish requires id and topic")
	}
	if !isJSONObject(msg) {
		return nil, errors.New("robotgateway protocol: publish msg must be a JSON object")
	}
	return json.Marshal(struct {
		Op    string          `json:"op"`
		ID    string          `json:"id"`
		Topic string          `json:"topic"`
		Msg   json.RawMessage `json:"msg"`
	}{Op: "publish", ID: id, Topic: topic, Msg: msg})
}

// EncodeCallService 渲染服务调用帧；args 必须是 JSON 对象。
func EncodeCallService(id, service string, args json.RawMessage) ([]byte, error) {
	if strings.TrimSpace(id) == "" || strings.TrimSpace(service) == "" {
		return nil, errors.New("robotgateway protocol: call_service requires id and service")
	}
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	if !isJSONObject(args) {
		return nil, errors.New("robotgateway protocol: call_service args must be a JSON object")
	}
	return json.Marshal(struct {
		Op      string          `json:"op"`
		ID      string          `json:"id"`
		Service string          `json:"service"`
		Args    json.RawMessage `json:"args"`
	}{Op: "call_service", ID: id, Service: service, Args: args})
}

// Telemetry 是设备推送的遥测帧（单向、无 id）。
type Telemetry struct {
	// Topic 是遥测话题名。
	Topic string
	// Msg 是话题载荷，形态以设备实现为准（多为 {"data": ...} 单层包装）。
	Msg json.RawMessage
}

// ParseTelemetry 解析入站遥测 publish。
//
// 与出站 publish 的区别：遥测没有 id、不应答；缺 topic 或 msg 非对象时
// 视为畸形遥测（计入 malformed 计数），而不是会话级错误。
func ParseTelemetry(payload []byte) (Telemetry, error) {
	var frame struct {
		ID    string          `json:"id"`
		Topic string          `json:"topic"`
		Msg   json.RawMessage `json:"msg"`
	}
	if err := json.Unmarshal(payload, &frame); err != nil {
		return Telemetry{}, ErrMalformedFrame
	}
	if frame.ID != "" {
		// 带 id 的 publish 是平台请求的回显或设备异常，不按遥测处理。
		return Telemetry{}, errors.New("robotgateway protocol: publish with id is not telemetry")
	}
	topic := strings.TrimSpace(frame.Topic)
	if topic == "" || !isJSONObject(frame.Msg) {
		return Telemetry{}, ErrMalformedFrame
	}
	return Telemetry{Topic: topic, Msg: frame.Msg}, nil
}

func isJSONObject(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) > 0 && trimmed[0] == '{' && json.Valid(trimmed)
}
