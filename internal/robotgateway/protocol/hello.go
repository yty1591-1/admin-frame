// Package protocol 实现 ros-gateway 0.1.0 隧道帧的解析、校验与渲染。
//
// 本包只做纯数据变换：不读写网络、不访问仓储、不产生随机数；
// 帧格式的每条规则（字段缺失、版本非法、scope 未知）都以「记录问题但不中断会话」
// 的方式表达，与 tunnel-protocol.md §5.4 / §6.2 / §14 的宽容语义一致。
// 会话调度属于 transport/tunnel，策略裁决属于 app。
package protocol

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var (
	// ErrNotHello 表示首帧不是 tunnel_hello。
	ErrNotHello = errors.New("robotgateway protocol: not tunnel_hello")
	// ErrInvalidHello 表示 hello 缺少必需的 robot_id。
	ErrInvalidHello = errors.New("robotgateway protocol: invalid tunnel_hello")
)

// 设备上报的 ROS profile 取值（决定设备侧话题/服务白名单）。
const (
	// ProfileSpike 是早期探针 profile，只开放 /battery_state。
	ProfileSpike = "spike"
	// ProfileRK3588 是量产机型 profile。
	ProfileRK3588 = "rk3588"
)

// Hello 是 tunnel_hello 的解析结果。
//
// 版本维度刻意拆成「原文 + 是否可解析」两个字段：契约要求缺失或非法的版本
// 只记录不拒绝登录，空串无法同时表达「没发」和「发错了」，
// 灰度决策必须能区分这两种情况。
type Hello struct {
	// RobotID 是设备 SN，登录身份的唯一依据（与证书指纹同源）。
	RobotID string
	// FirmwareVersion 是上报原文，缺失时为空串。
	FirmwareVersion string
	// FirmwareKnown 表示 FirmwareVersion 是三段式语义化版本。
	FirmwareKnown bool
	// ROSProfile 是上报原文，缺失时为空串。
	ROSProfile string
	// ProfileKnown 表示 ROSProfile 属于已知 profile 集合。
	ProfileKnown bool
	// ROSDistro 是可选字段；设备未编译 ROS 后端时整个键省略。
	ROSDistro string
	// DistroKnown 表示 ROSDistro 属于已知发行版集合（空值视为未上报，不算异常）。
	DistroKnown bool
	// Issues 是逐条记录的契约偏差，按固定顺序排列，供日志与台账展示。
	Issues []string
}

type helloFrame struct {
	Op              string  `json:"op"`
	RobotID         string  `json:"robot_id"`
	FirmwareVersion *string `json:"firmware_version"`
	ROSProfile      *string `json:"ros_profile"`
	ROSDistro       *string `json:"ros_distro"`
}

// ParseHello 解析首帧 tunnel_hello。
//
// 只有 op 不是 tunnel_hello 或 robot_id 缺失才返回错误；
// 版本字段的缺失与非法值写入 Issues，不影响登录判定。
func ParseHello(line []byte) (Hello, error) {
	var frame helloFrame
	if err := json.Unmarshal(line, &frame); err != nil {
		return Hello{}, fmt.Errorf("%w: %s", ErrInvalidHello, "malformed json")
	}
	if frame.Op != "tunnel_hello" {
		return Hello{}, ErrNotHello
	}
	robotID := strings.TrimSpace(frame.RobotID)
	if robotID == "" {
		return Hello{}, ErrInvalidHello
	}
	hello := Hello{RobotID: robotID}

	switch {
	case frame.FirmwareVersion == nil || strings.TrimSpace(*frame.FirmwareVersion) == "":
		hello.Issues = append(hello.Issues, "firmware_version missing")
	default:
		hello.FirmwareVersion = strings.TrimSpace(*frame.FirmwareVersion)
		if _, ok := ParseSemver(hello.FirmwareVersion); ok {
			hello.FirmwareKnown = true
		} else {
			hello.Issues = append(hello.Issues, "firmware_version not semver: "+hello.FirmwareVersion)
		}
	}

	switch {
	case frame.ROSProfile == nil || strings.TrimSpace(*frame.ROSProfile) == "":
		hello.Issues = append(hello.Issues, "ros_profile missing")
	default:
		hello.ROSProfile = strings.TrimSpace(*frame.ROSProfile)
		if KnownProfile(hello.ROSProfile) {
			hello.ProfileKnown = true
		} else {
			hello.Issues = append(hello.Issues, "ros_profile unknown: "+hello.ROSProfile)
		}
	}

	if frame.ROSDistro != nil && strings.TrimSpace(*frame.ROSDistro) != "" {
		hello.ROSDistro = strings.TrimSpace(*frame.ROSDistro)
		if KnownDistro(hello.ROSDistro) {
			hello.DistroKnown = true
		} else {
			hello.Issues = append(hello.Issues, "ros_distro unknown: "+hello.ROSDistro)
		}
	}
	return hello, nil
}

// Semver 是三段式语义化版本。
type Semver struct {
	// Major 是主版本号。
	Major int
	// Minor 是次版本号。
	Minor int
	// Patch 是修订号。
	Patch int
}

// ParseSemver 解析三段式版本，允许 `-预发布` 与 `+构建` 后缀。
//
// 故意不实现完整 semver 2.0 比较语义：平台只用于版本矩阵与灰度判定，
// 需要的是「能不能解析成三段数字」，而不是预发布标识的排序规则。
func ParseSemver(raw string) (Semver, bool) {
	core := strings.TrimSpace(raw)
	if core == "" {
		return Semver{}, false
	}
	if idx := strings.IndexAny(core, "-+"); idx >= 0 {
		core = core[:idx]
	}
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Semver{}, false
	}
	values := make([]int, 3)
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return Semver{}, false
		}
		for _, ch := range part {
			if ch < '0' || ch > '9' {
				return Semver{}, false
			}
		}
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return Semver{}, false
		}
		values[i] = value
	}
	return Semver{Major: values[0], Minor: values[1], Patch: values[2]}, true
}

// KnownProfile 判断 profile 是否在契约声明的集合内。
func KnownProfile(profile string) bool {
	switch profile {
	case ProfileSpike, ProfileRK3588:
		return true
	}
	return false
}

// KnownDistro 判断 ROS 发行版是否在契约声明的集合内。
func KnownDistro(distro string) bool {
	switch distro {
	case "humble", "jazzy":
		return true
	}
	return false
}
