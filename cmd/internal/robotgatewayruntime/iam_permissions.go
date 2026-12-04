package robotgatewayruntime

import (
	"context"
	"errors"
	"sort"

	"github.com/admin-frame/admin-frame/internal/iam"
	iamdomain "github.com/admin-frame/admin-frame/internal/iam/domain"
	"github.com/admin-frame/admin-frame/internal/robotgateway/domain"
)

// ErrPermissionSnapshotUnavailable 表示无法读取 IAM 权限快照。
var ErrPermissionSnapshotUnavailable = errors.New("robotgateway: permission snapshot unavailable")

// IAMPermissionProvider 将 IAM 权限码映射为机器人 scope。
type IAMPermissionProvider struct {
	Snapshots iamdomain.SnapshotRepository
}

var robotScopes = map[domain.Scope]iam.PermissionCode{
	domain.ScopeStateRead:       iam.PermissionCode("robot:state:read"),
	domain.ScopeStateSubscribe:  iam.PermissionCode("robot:state:subscribe"),
	domain.ScopeMotionAcquire:   iam.PermissionCode("robot:motion:acquire"),
	domain.ScopeMotionCommand:   iam.PermissionCode("robot:motion:command"),
	domain.ScopeMotionSpeed:     iam.PermissionCode("robot:motion:speed"),
	domain.ScopeControlMode:     iam.PermissionCode("robot:control:mode"),
	domain.ScopeNetworkCellular: iam.PermissionCode("robot:network:cellular"),
	domain.ScopeNetworkWiFi:     iam.PermissionCode("robot:network:wifi"),
	domain.ScopeAuthRevoke:      iam.PermissionCode("robot:auth:revoke"),
	domain.ScopeBodyConnect:     iam.PermissionCode("robot:body:connect"),
	domain.ScopeBodyStand:       iam.PermissionCode("robot:body:stand"),
	domain.ScopeBodyLie:         iam.PermissionCode("robot:body:lie"),
	domain.ScopeBodySkill:       iam.PermissionCode("robot:body:skill"),
	domain.ScopeBodyGeneralMode: iam.PermissionCode("robot:body:general_mode"),
	domain.ScopeBodyStairEnter:  iam.PermissionCode("robot:body:stair_enter"),
	domain.ScopeNavMission:      iam.PermissionCode("robot:navigation:mission"),
	domain.ScopeNavCharge:       iam.PermissionCode("robot:navigation:charge"),
	domain.ScopeVoiceControl:    iam.PermissionCode("robot:voice:control"),
	domain.ScopeHMIAlarm:        iam.PermissionCode("robot:hmi:alarm"),
}

// AuthorizedScopes 返回用户对指定机器人已授权的 scope 列表。
func (p IAMPermissionProvider) AuthorizedScopes(ctx context.Context, subject, tenantID, robotID string) ([]string, error) {
	if p.Snapshots == nil || subject == "" || tenantID == "" || robotID == "" {
		return nil, ErrPermissionSnapshotUnavailable
	}
	snapshot, err := p.Snapshots.Load(ctx, iamdomain.SubjectQuery{
		Channel: iamdomain.ChannelBiz, SubjectType: iamdomain.SubjectMerchantStaff,
		SubjectID: subject, MerchantID: tenantID,
	})
	if err != nil {
		return nil, err
	}
	if snapshot == nil || snapshot.Channel != iamdomain.ChannelBiz || snapshot.SubjectID != subject || snapshot.MerchantID != tenantID {
		return nil, ErrPermissionSnapshotUnavailable
	}
	granted := make(map[iam.PermissionCode]struct{}, len(snapshot.Permissions))
	for _, code := range snapshot.Permissions {
		granted[code] = struct{}{}
	}
	out := make([]string, 0, len(robotScopes))
	for scope, permission := range robotScopes {
		if _, ok := granted[permission]; ok {
			out = append(out, string(scope))
		}
	}
	sort.Strings(out)
	return out, nil
}
