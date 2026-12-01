package protocol

import (
	"errors"
	"strings"
	"testing"
)

const sampleManifest = `{"op":"capability_manifest","schema":1,"revision":"fnv1a:84ae266a5b320200","profile":"rk3588",
 "topics":[{"name":"/battery_state","type":"sensor_msgs/msg/BatteryState","dir":"read","scope":"state.subscribe","present":true},
           {"name":"/cmd_vel_limited","type":"geometry_msgs/msg/Twist","dir":"write","scope":"motion.command+motion.acquire","present":null},
           {"name":"/zsibot/version","type":"std_msgs/msg/String","dir":"read","scope":"-","present":true}],
 "services":[{"name":"/stand_up","type":"std_srvs/srv/Trigger","scope":"body.stand","entry":"tunnel","present":null}],
 "extensions":[{"id":"motion","available":true},{"id":"nav","available":false}]}`

func TestParseManifest(t *testing.T) {
	manifest, err := ParseManifest([]byte(sampleManifest))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if manifest.Schema != 1 || manifest.Profile != "rk3588" {
		t.Fatalf("头部字段错误: %+v", manifest)
	}
	if !manifest.RevisionWellFormed {
		t.Fatalf("revision 应被识别为合规: %q", manifest.Revision)
	}
	if len(manifest.Topics) != 3 || len(manifest.Services) != 1 || len(manifest.Extensions) != 2 {
		t.Fatalf("条目数量错误: %+v", manifest)
	}
	if len(manifest.Issues) != 0 {
		t.Fatalf("完整清单不应有问题: %v", manifest.Issues)
	}
}

// 候选集只做收集：`+` 拆分、`-` 忽略、结果去重并排序。
func TestManifestCandidateScopes(t *testing.T) {
	manifest, err := ParseManifest([]byte(sampleManifest))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	got := strings.Join(manifest.CandidateScopes(), ",")
	want := "body.stand,motion.acquire,motion.command,state.subscribe"
	if got != want {
		t.Fatalf("候选集=%s，期望 %s", got, want)
	}
}

func TestManifestReadTopics(t *testing.T) {
	manifest, err := ParseManifest([]byte(sampleManifest))
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	topics := manifest.ReadTopics()
	if len(topics) != 2 || topics[0] != "/battery_state" || topics[1] != "/zsibot/version" {
		t.Fatalf("只读话题错误: %v", topics)
	}
	if !manifest.HasReadTopic("/battery_state") {
		t.Fatal("应识别 /battery_state")
	}
	if manifest.HasReadTopic("/cmd_vel_limited") {
		t.Fatal("write 话题不属于只读集合")
	}
}

func TestParseManifestRejectsUnsupportedSchema(t *testing.T) {
	payload := []byte(`{"op":"capability_manifest","schema":2,"revision":"fnv1a:84ae266a5b320200"}`)
	if _, err := ParseManifest(payload); !errors.Is(err, ErrUnsupportedSchema) {
		t.Fatalf("schema=2 应拒绝，实际 %v", err)
	}
}

func TestParseManifestRejectsWrongOp(t *testing.T) {
	if _, err := ParseManifest([]byte(`{"op":"subscribe"}`)); !errors.Is(err, ErrNotManifest) {
		t.Fatalf("非清单帧应返回 ErrNotManifest，实际 %v", err)
	}
}

func TestParseManifestRecordsIssues(t *testing.T) {
	payload := []byte(`{"op":"capability_manifest","schema":1,"revision":"84ae266a5b320200",
	 "topics":[{"name":"","scope":"state.subscribe"},{"name":"/battery_state","dir":"read","scope":"state.subscribe"}],
	 "services":[],"extensions":[{"id":""}]}`)
	manifest, err := ParseManifest(payload)
	if err != nil {
		t.Fatalf("问题项不应阻断解析: %v", err)
	}
	if manifest.RevisionWellFormed {
		t.Fatal("非法 revision 不应被标记为合规")
	}
	joined := strings.Join(manifest.Issues, "|")
	for _, want := range []string{"revision malformed", "topic without name", "extension without id"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("缺少问题记录 %q: %v", want, manifest.Issues)
		}
	}
	if len(manifest.Topics) != 1 || manifest.Topics[0].Name != "/battery_state" {
		t.Fatalf("无名条目应被跳过: %+v", manifest.Topics)
	}
}

func TestParseManifestMalformedJSON(t *testing.T) {
	if _, err := ParseManifest([]byte(`{"op":"capability_manifest"`)); err == nil {
		t.Fatal("语法错误应报错")
	}
}
