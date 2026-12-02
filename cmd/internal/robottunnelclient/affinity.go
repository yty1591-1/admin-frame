package robottunnelclient

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
)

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
