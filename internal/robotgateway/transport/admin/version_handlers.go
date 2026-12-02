package admin

import (
	"net/http"
	"strings"
	"time"

	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
	"github.com/admin-frame/admin-frame/internal/shared/apiresp"
)

// deviceVersionResponse 是版本台账的单条响应。
type deviceVersionResponse struct {
	RobotID         string    `json:"robot_id"`
	FirmwareVersion string    `json:"firmware_version"`
	FirmwareKnown   bool      `json:"firmware_known"`
	ROSProfile      string    `json:"ros_profile"`
	ProfileKnown    bool      `json:"profile_known"`
	ROSDistro       string    `json:"ros_distro,omitempty"`
	DistroKnown     bool      `json:"distro_known"`
	Issues          []string  `json:"issues"`
	ObservedAt      time.Time `json:"observed_at"`
}

// GetVersion 处理 GET /admin/v1/robots/devices/{robot_id}/version。
func (h *Handler) GetVersion(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	entry, err := h.versions.Get(r.Context(), r.PathValue("robot_id"))
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	apiresp.OK(w, toVersionResponse(entry), traceID)
}

// ListVersions 处理 GET /admin/v1/robots/versions。
func (h *Handler) ListVersions(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	page, pageSize, err := parsePagination(r)
	if err != nil {
		apiresp.FromError(w, err, traceID)
		return
	}
	entries, total, err := h.versions.List(r.Context(), domain.DeviceLedgerFilter{
		ROSProfile:      strings.TrimSpace(r.URL.Query().Get("ros_profile")),
		FirmwareVersion: strings.TrimSpace(r.URL.Query().Get("firmware_version")),
		Limit:           pageSize,
		Offset:          pageOffset(page, pageSize),
	})
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]deviceVersionResponse, 0, len(entries))
	for _, entry := range entries {
		items = append(items, toVersionResponse(entry))
	}
	apiresp.OK(w, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize}, traceID)
}

// versionBucketResponse 是版本分布的一档。
type versionBucketResponse struct {
	ROSProfile      string `json:"ros_profile"`
	FirmwareVersion string `json:"firmware_version"`
	FirmwareKnown   bool   `json:"firmware_known"`
	Count           int    `json:"count"`
}

// VersionSummary 处理 GET /admin/v1/robots/versions/summary。
//
// 灰度决策的数据源：按 profile × 固件版本给出设备数，未知版本单独成档
// （firmware_known=false），避免把旧固件混进 0.1.0 的计数里。
func (h *Handler) VersionSummary(w http.ResponseWriter, r *http.Request) {
	traceID := apiresp.TraceIDFromContext(r.Context())
	buckets, err := h.versions.Distribution(r.Context())
	if err != nil {
		apiresp.FromError(w, mapError(err), traceID)
		return
	}
	items := make([]versionBucketResponse, 0, len(buckets))
	total := 0
	for _, bucket := range buckets {
		total += bucket.Count
		items = append(items, versionBucketResponse{
			ROSProfile: bucket.ROSProfile, FirmwareVersion: bucket.FirmwareVersion,
			FirmwareKnown: bucket.FirmwareKnown, Count: bucket.Count,
		})
	}
	apiresp.OK(w, map[string]any{"items": items, "total": total}, traceID)
}

func toVersionResponse(entry domain.DeviceLedgerEntry) deviceVersionResponse {
	issues := entry.Issues
	if issues == nil {
		issues = []string{}
	}
	return deviceVersionResponse{
		RobotID: entry.RobotID, FirmwareVersion: entry.FirmwareVersion, FirmwareKnown: entry.FirmwareKnown,
		ROSProfile: entry.ROSProfile, ProfileKnown: entry.ProfileKnown,
		ROSDistro: entry.ROSDistro, DistroKnown: entry.DistroKnown,
		Issues: issues, ObservedAt: entry.ObservedAt.UTC(),
	}
}
