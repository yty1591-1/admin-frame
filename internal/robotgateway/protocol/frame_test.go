package protocol

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestParseEnvelope(t *testing.T) {
	env, err := ParseEnvelope([]byte(`{"op":"ping","ts_ms":12}` + "\n"))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if env.Op != "ping" || len(env.Payload) == 0 {
		t.Fatalf("解析结果错误: %+v", env)
	}
}

// 契约 §13.1 用例 9：顶层是数组的 JSON 属于畸形帧。
func TestParseEnvelopeRejectsNonObject(t *testing.T) {
	if _, err := ParseEnvelope([]byte(`[{"op":"ping"}]`)); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("顶层数组应判为畸形帧，实际 %v", err)
	}
	if _, err := ParseEnvelope([]byte(`{"op":`)); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("语法错误应判为畸形帧，实际 %v", err)
	}
	if _, err := ParseEnvelope(nil); !errors.Is(err, ErrMalformedFrame) {
		t.Fatalf("空帧应判为畸形帧，实际 %v", err)
	}
}

// 契约 §7.7：缺少 op 要回 "missing op"，与畸形帧区分。
func TestParseEnvelopeMissingOp(t *testing.T) {
	if _, err := ParseEnvelope([]byte(`{"robot_id":"robot-1"}`)); !errors.Is(err, ErrMissingOp) {
		t.Fatalf("缺 op 应返回 ErrMissingOp，实际 %v", err)
	}
	if _, err := ParseEnvelope([]byte(`{"op":"   "}`)); !errors.Is(err, ErrMissingOp) {
		t.Fatalf("空白 op 应返回 ErrMissingOp，实际 %v", err)
	}
	if _, err := ParseEnvelope([]byte(`{"op":123}`)); !errors.Is(err, ErrMissingOp) {
		t.Fatalf("非字符串 op 应返回 ErrMissingOp，实际 %v", err)
	}
}

func TestParsePingWithoutTimestamp(t *testing.T) {
	ping := ParsePing([]byte(`{"op":"ping"}`))
	if ping.TsMs != nil {
		t.Fatalf("缺 ts_ms 时应为空: %+v", ping)
	}
	ping = ParsePing([]byte(`{"op":"ping","ts_ms":1795766400123}`))
	if ping.TsMs == nil || *ping.TsMs != 1795766400123 {
		t.Fatalf("ts_ms 解析错误: %+v", ping)
	}
}

func TestStatusSucceeded(t *testing.T) {
	cases := []struct {
		payload string
		want    bool
	}{
		{`{"op":"status","level":"info","msg":"ok","data":{}}`, true},
		{`{"op":"status","level":"info","code":"deny_scope"}`, false},
		{`{"op":"status","level":"error","code":"internal","msg":"boom"}`, false},
		{`{"op":"status"}`, false},
	}
	for _, tc := range cases {
		status, err := ParseStatus([]byte(tc.payload))
		if err != nil {
			t.Fatalf("%s 解析失败: %v", tc.payload, err)
		}
		if status.Succeeded() != tc.want {
			t.Fatalf("%s Succeeded()=%v，期望 %v", tc.payload, status.Succeeded(), tc.want)
		}
	}
	status, err := ParseStatus([]byte(`{"level":"info","data":{"topic":"/battery_state"}}`))
	if err != nil || !status.HasData {
		t.Fatalf("data 存在时应标记 HasData: %+v err=%v", status, err)
	}
}

// 契约 §5.4：granted 为空必须序列化成 []，否则设备判为 unsupported_op。
func TestEncodeCapabilityAckEmptyGrantedIsArray(t *testing.T) {
	frame, err := EncodeCapabilityAck("fnv1a:84ae266a5b320200", nil)
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if !strings.Contains(string(frame), `"granted":[]`) {
		t.Fatalf("空授权应输出 []: %s", frame)
	}
	if strings.Contains(string(frame), "null") {
		t.Fatalf("不应出现 null: %s", frame)
	}
	frame, err = EncodeCapabilityAck("", []string{"state.subscribe"})
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if strings.Contains(string(frame), "revision") {
		t.Fatalf("revision 为空时应省略该键: %s", frame)
	}
	var decoded map[string]any
	if err := json.Unmarshal(frame, &decoded); err != nil {
		t.Fatalf("输出不是合法 JSON: %v", err)
	}
	if decoded["op"] != "capability_ack" {
		t.Fatalf("op 错误: %v", decoded["op"])
	}
}

func TestEncodeStatusReply(t *testing.T) {
	frame, err := EncodeStatusReply(StatusReply{Level: StatusError, Code: "unsupported_op", Msg: "op not supported"})
	if err != nil {
		t.Fatalf("渲染失败: %v", err)
	}
	if !strings.Contains(string(frame), `"op":"status"`) || strings.Contains(string(frame), "null") {
		t.Fatalf("status 帧内容错误: %s", frame)
	}
	if _, err := EncodeStatusReply(StatusReply{Level: "fatal", Msg: "x"}); err == nil {
		t.Fatal("非法 level 应报错")
	}
}

func TestEncodePongAndRevoke(t *testing.T) {
	pong, err := EncodePong(1795766400123)
	if err != nil || string(pong) != `{"op":"pong","ts_ms":1795766400123}` {
		t.Fatalf("pong 帧错误: %s err=%v", pong, err)
	}
	revoke, err := EncodeRevokeKeys()
	if err != nil || string(revoke) != `{"op":"auth.revoke_keys"}` {
		t.Fatalf("revoke 帧错误: %s err=%v", revoke, err)
	}
}
