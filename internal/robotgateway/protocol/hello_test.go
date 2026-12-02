package protocol

import (
	"errors"
	"strings"
	"testing"
)

func TestParseHelloFullFields(t *testing.T) {
	line := []byte(`{"op":"tunnel_hello","robot_id":"XSR3126470000168","firmware_version":"0.1.0","ros_profile":"rk3588","ros_distro":"humble"}`)
	hello, err := ParseHello(line)
	if err != nil {
		t.Fatalf("解析失败: %v", err)
	}
	if hello.RobotID != "XSR3126470000168" || hello.FirmwareVersion != "0.1.0" || hello.ROSProfile != "rk3588" || hello.ROSDistro != "humble" {
		t.Fatalf("字段解析错误: %+v", hello)
	}
	if !hello.FirmwareKnown || !hello.ProfileKnown || !hello.DistroKnown {
		t.Fatalf("三段式版本与已知 profile 应被识别: %+v", hello)
	}
	if len(hello.Issues) != 0 {
		t.Fatalf("完整帧不应有问题: %v", hello.Issues)
	}
}

// 契约 §6.2：版本字段缺失只记录，不影响登录。
func TestParseHelloMissingVersionFields(t *testing.T) {
	hello, err := ParseHello([]byte(`{"op":"tunnel_hello","robot_id":"robot-1"}`))
	if err != nil {
		t.Fatalf("缺版本字段不应报错: %v", err)
	}
	if hello.FirmwareKnown || hello.ProfileKnown {
		t.Fatalf("缺失字段不应被判为已知: %+v", hello)
	}
	joined := strings.Join(hello.Issues, "|")
	if !strings.Contains(joined, "firmware_version missing") || !strings.Contains(joined, "ros_profile missing") {
		t.Fatalf("应记录两处缺失: %v", hello.Issues)
	}
	if strings.Contains(joined, "ros_distro") {
		t.Fatalf("ros_distro 是可选项，缺失不算问题: %v", hello.Issues)
	}
}

func TestParseHelloInvalidValues(t *testing.T) {
	hello, err := ParseHello([]byte(`{"op":"tunnel_hello","robot_id":"robot-1","firmware_version":"v1.2","ros_profile":"rk9999","ros_distro":"melodic"}`))
	if err != nil {
		t.Fatalf("非法值不应拒绝登录: %v", err)
	}
	if hello.FirmwareKnown || hello.ProfileKnown || hello.DistroKnown {
		t.Fatalf("非法值不应被判为已知: %+v", hello)
	}
	joined := strings.Join(hello.Issues, "|")
	for _, want := range []string{"not semver", "ros_profile unknown", "ros_distro unknown"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("缺少问题记录 %q: %v", want, hello.Issues)
		}
	}
}

func TestParseHelloRejectsBadFrames(t *testing.T) {
	if _, err := ParseHello([]byte(`{"op":"auth.keys","robot_id":"robot-1"}`)); !errors.Is(err, ErrNotHello) {
		t.Fatalf("非 hello 首帧应返回 ErrNotHello，实际 %v", err)
	}
	if _, err := ParseHello([]byte(`{"op":"tunnel_hello","robot_id":"  "}`)); !errors.Is(err, ErrInvalidHello) {
		t.Fatalf("缺 robot_id 应返回 ErrInvalidHello，实际 %v", err)
	}
	if _, err := ParseHello([]byte(`not json`)); !errors.Is(err, ErrInvalidHello) {
		t.Fatalf("非 JSON 应返回 ErrInvalidHello，实际 %v", err)
	}
}

func TestParseSemver(t *testing.T) {
	cases := []struct {
		raw  string
		want bool
	}{
		{"0.1.0", true},
		{"1.2.3", true},
		{"1.2.3-rc.1", true},
		{"1.2.3+build5", true},
		{"1.2", false},
		{"1.2.3.4", false},
		{"01.2.3", false},
		{"1.2.x", false},
		{"", false},
		{"v1.2.3", false},
	}
	for _, tc := range cases {
		if _, ok := ParseSemver(tc.raw); ok != tc.want {
			t.Fatalf("ParseSemver(%q)=%v，期望 %v", tc.raw, ok, tc.want)
		}
	}
}

func TestValidRevision(t *testing.T) {
	cases := map[string]bool{
		"fnv1a:84ae266a5b320200": true,
		"fnv1a:84AE266A5B320200": false,
		"fnv1a:84ae266a5b32020":  false,
		"84ae266a5b320200":       false,
		"":                       false,
	}
	for revision, want := range cases {
		if got := ValidRevision(revision); got != want {
			t.Fatalf("ValidRevision(%q)=%v，期望 %v", revision, got, want)
		}
	}
}
