package domain

import (
	"context"
	"errors"
	"strings"
	"time"
)

var (
	// ErrInvalidInstallProgress 表示进度上报字段非法。
	ErrInvalidInstallProgress = errors.New("robotgateway: invalid install progress")
	// ErrInstallProgressNotFound 表示尚无进度记录。
	ErrInstallProgressNotFound = errors.New("robotgateway: install progress not found")
)

// InstallProgressStatus 是单次上报的状态。
type InstallProgressStatus string

const (
	// InstallProgressStarted 表示该阶段已开始。
	InstallProgressStarted InstallProgressStatus = "started"
	// InstallProgressSucceeded 表示该阶段成功结束。
	InstallProgressSucceeded InstallProgressStatus = "succeeded"
	// InstallProgressFailed 表示该阶段失败。
	InstallProgressFailed InstallProgressStatus = "failed"
)

// ValidInstallProgressStage 校验引导阶段枚举。
func ValidInstallProgressStage(stage string) bool {
	switch strings.TrimSpace(stage) {
	case "preflight", "probe", "fetch", "write", "reach", "redeem", "failed":
		return true
	default:
		return false
	}
}

// ValidInstallProgressStatus 校验上报状态枚举。
func ValidInstallProgressStatus(status string) bool {
	switch InstallProgressStatus(strings.TrimSpace(status)) {
	case InstallProgressStarted, InstallProgressSucceeded, InstallProgressFailed:
		return true
	default:
		return false
	}
}

// InstallProgress 是一条引导进度记录（不含 token）。
type InstallProgress struct {
	ID         int64
	RobotID    string
	LinkID     int64
	Stage      string
	Status     InstallProgressStatus
	Detail     string
	ReportedAt time.Time
	CreatedAt  time.Time
}

// NewInstallProgress 校验并构造进度记录。
func NewInstallProgress(
	id, linkID int64,
	robotID, stage, status, detail string,
	reportedAt, createdAt time.Time,
) (InstallProgress, error) {
	p := InstallProgress{
		ID:         id,
		RobotID:    strings.TrimSpace(robotID),
		LinkID:     linkID,
		Stage:      strings.TrimSpace(stage),
		Status:     InstallProgressStatus(strings.TrimSpace(status)),
		Detail:     strings.TrimSpace(detail),
		ReportedAt: reportedAt.UTC(),
		CreatedAt:  createdAt.UTC(),
	}
	if p.ID <= 0 || p.LinkID <= 0 || p.RobotID == "" || !ValidInstallProgressStage(p.Stage) ||
		!ValidInstallProgressStatus(string(p.Status)) || p.ReportedAt.IsZero() || p.CreatedAt.IsZero() {
		return InstallProgress{}, ErrInvalidInstallProgress
	}
	if len(p.Detail) > 512 {
		return InstallProgress{}, ErrInvalidInstallProgress
	}
	return p, nil
}

// InstallProgressRepository 持久化引导进度。
type InstallProgressRepository interface {
	Append(ctx context.Context, progress InstallProgress) error
	LatestByRobotID(ctx context.Context, robotID string) (InstallProgress, error)
}
