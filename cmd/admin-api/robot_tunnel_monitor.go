package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/cmd/internal/robottunnelclient"
	robotgatewayapp "github.com/admin-frame/admin-frame/internal/robotgateway/app"
	robotgatewayadmin "github.com/admin-frame/admin-frame/internal/robotgateway/transport/admin"
	"github.com/admin-frame/admin-frame/internal/shared/apperr"
)

type robotTunnelMonitor struct {
	client *robottunnelclient.Client
}

func (m robotTunnelMonitor) Session(ctx context.Context, robotID string) (robotgatewayadmin.TunnelSessionSnapshot, error) {
	if m.client == nil || !m.client.Enabled() {
		return robotgatewayadmin.TunnelSessionSnapshot{}, errors.New("robot tunnel monitor is not configured")
	}
	session, err := m.client.Session(ctx, robotID)
	if err != nil {
		// 40900：动作/路由面会话不可用；40400：本副本 GET /session 无会话。
		// 二者对 Admin 控制台都是「离线快照」，不得抬成 503 依赖故障。
		var apiErr *robottunnelclient.APIError
		if errors.Is(err, robottunnelclient.ErrSessionUnavailable) ||
			(errors.As(err, &apiErr) && (apiErr.Code == 40900 || apiErr.Code == 40400)) {
			return robotgatewayadmin.TunnelSessionSnapshot{}, robotgatewayapp.ErrSessionUnavailable
		}
		return robotgatewayadmin.TunnelSessionSnapshot{}, err
	}
	return robotgatewayadmin.TunnelSessionSnapshot{
		Connected:          session.Connected,
		KeysReady:          session.KeysReady,
		KeySetVersion:      session.KeySetVersion,
		FirmwareVersion:    session.FirmwareVersion,
		FirmwareKnown:      session.FirmwareKnown,
		ROSProfile:         session.ROSProfile,
		ProfileKnown:       session.ProfileKnown,
		ROSDistro:          session.ROSDistro,
		CapabilityRevision: session.CapabilityRevision,
		GrantedScopes:      session.GrantedScopes,
		ReadTopics:         session.ReadTopics,
		Routable:           !m.client.AffinityEnabled() || session.Routable,
		UpdatedAt:          session.UpdatedAt,
	}, nil
}

func (m robotTunnelMonitor) Telemetry(ctx context.Context, robotID, ownerID string, topics []string) ([]robotgatewayadmin.TelemetrySnapshot, error) {
	if m.client == nil || !m.client.Enabled() {
		return nil, errors.New("robot tunnel telemetry is not configured")
	}
	acquired := make([]string, 0, len(topics))
	for _, topic := range topics {
		if err := m.client.AcquireSubscriptionLease(ctx, robotID, topic, ownerID, 500, 20*time.Second); err != nil {
			for _, held := range acquired {
				_ = m.client.ReleaseSubscriptionLease(context.Background(), robotID, held, ownerID)
			}
			return nil, mapRobotTunnelTelemetryError(err)
		}
		acquired = append(acquired, topic)
	}
	samples, err := m.client.Telemetry(ctx, robotID, topics)
	if err != nil {
		return nil, mapRobotTunnelTelemetryError(err)
	}
	out := make([]robotgatewayadmin.TelemetrySnapshot, 0, len(samples))
	for _, sample := range samples {
		out = append(out, robotgatewayadmin.TelemetrySnapshot{
			Topic: sample.Topic, Message: sample.Msg,
			ReceivedAgeMs: sample.ReceivedAgeMs, ReceivedAt: sample.ReceivedAt,
		})
	}
	return out, nil
}

func (m robotTunnelMonitor) ReleaseTelemetry(ctx context.Context, robotID, ownerID string, topics []string) error {
	if m.client == nil || !m.client.Enabled() {
		return errors.New("robot tunnel telemetry is not configured")
	}
	var firstErr error
	for _, topic := range topics {
		if err := m.client.ReleaseSubscriptionLease(ctx, robotID, topic, ownerID); err != nil && firstErr == nil {
			firstErr = mapRobotTunnelTelemetryError(err)
		}
	}
	return firstErr
}

func (m robotTunnelMonitor) CallService(ctx context.Context, robotID, service string, args []byte, idempotencyKey string) error {
	if m.client == nil || !m.client.Enabled() {
		return apperr.Unavailable("robot tunnel control is not configured")
	}
	err := m.client.CallServiceWithIdempotencyKey(ctx, robotID, service, json.RawMessage(args), idempotencyKey)
	if err != nil {
		return mapRobotTunnelActionError(err)
	}
	return nil
}

func (m robotTunnelMonitor) Publish(ctx context.Context, robotID, topic string, msg []byte, idempotencyKey string) error {
	if m.client == nil || !m.client.Enabled() {
		return apperr.Unavailable("robot tunnel control is not configured")
	}
	err := m.client.PublishWithIdempotencyKey(ctx, robotID, topic, json.RawMessage(msg), idempotencyKey)
	if err != nil {
		return mapRobotTunnelActionError(err)
	}
	return nil
}

func mapRobotTunnelTelemetryError(err error) error {
	switch {
	case errors.Is(err, robottunnelclient.ErrSessionUnavailable):
		return apperr.Conflict("robot tunnel session unavailable")
	case errors.Is(err, robottunnelclient.ErrScopeDenied):
		return apperr.Forbidden("robot read capability denied")
	case errors.Is(err, robottunnelclient.ErrResourceNotFound):
		return apperr.NotFound("topic is not in the device read capability manifest")
	case errors.Is(err, robottunnelclient.ErrQuotaExceeded):
		return apperr.TooManyRequests("robot telemetry subscription quota exceeded")
	case errors.Is(err, robottunnelclient.ErrDeviceTimeout), errors.Is(err, robottunnelclient.ErrRegistryUnavailable), errors.Is(err, robottunnelclient.ErrAffinityUnreachable):
		return apperr.Unavailable("robot telemetry request timed out or is temporarily unavailable")
	default:
		return apperr.Unavailable("robot telemetry request failed")
	}
}

func mapRobotTunnelActionError(err error) error {
	var apiErr *robottunnelclient.APIError
	if errors.As(err, &apiErr) && apiErr.Code == 40900 &&
		(strings.Contains(apiErr.Message, "mode_locked") || strings.Contains(apiErr.Message, "lease_invalid")) {
		return apperr.Conflict("robot control mode or motion lease rejected this action")
	}
	switch {
	case errors.Is(err, robottunnelclient.ErrSessionUnavailable):
		return apperr.Conflict("robot tunnel session unavailable")
	case errors.Is(err, robottunnelclient.ErrScopeDenied):
		return apperr.Forbidden("robot device capability denied")
	case errors.Is(err, robottunnelclient.ErrResourceNotFound):
		return apperr.NotFound("robot action is unavailable for this device")
	case errors.Is(err, robottunnelclient.ErrQuotaExceeded):
		return apperr.TooManyRequests("robot control quota exceeded")
	case errors.Is(err, robottunnelclient.ErrDeviceTimeout), errors.Is(err, robottunnelclient.ErrOutcomeUnknown):
		return fmt.Errorf("%w: %w", robotgatewayapp.ErrActionOutcomeUnknown,
			apperr.Unavailable("robot action result is unknown; verify device state before retrying"))
	case errors.Is(err, robottunnelclient.ErrRegistryUnavailable), errors.Is(err, robottunnelclient.ErrAffinityUnreachable):
		return apperr.Unavailable("robot tunnel route is unavailable")
	default:
		return apperr.Unavailable("robot control request failed")
	}
}
