package domain

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// ErrInvalidJWKS 表示公钥 JWKS 格式或内容不合法。
var ErrInvalidJWKS = errors.New("robotgateway: invalid public JWKS")

// KeySet 表示某台机器人某一版本的验签公钥集合。
type KeySet struct {
	ID        int64
	RobotID   string
	Version   string
	JWKS      string
	UpdatedAt time.Time
}
type jwksDocument struct {
	Keys []map[string]json.RawMessage `json:"keys"`
}

// NewKeySet 校验 JWKS 并构造公钥集合。
func NewKeySet(robotID, version, jwks string, now time.Time) (KeySet, error) {
	set := KeySet{RobotID: strings.TrimSpace(robotID), Version: strings.TrimSpace(version), JWKS: strings.TrimSpace(jwks), UpdatedAt: now.UTC()}
	if set.RobotID == "" || set.Version == "" || set.JWKS == "" || set.UpdatedAt.IsZero() {
		return KeySet{}, ErrInvalidJWKS
	}
	var document jwksDocument
	if err := json.Unmarshal([]byte(set.JWKS), &document); err != nil || len(document.Keys) == 0 {
		return KeySet{}, ErrInvalidJWKS
	}
	seenKID := make(map[string]struct{}, len(document.Keys))
	for _, key := range document.Keys {
		for _, field := range []string{"kid", "kty"} {
			if len(key[field]) == 0 {
				return KeySet{}, ErrInvalidJWKS
			}
		}
		for _, field := range []string{"d", "p", "q", "dp", "dq", "qi", "oth", "k"} {
			if _, exists := key[field]; exists {
				return KeySet{}, ErrInvalidJWKS
			}
		}
		// kid 必须在集合内唯一：网关按 kid 选验签公钥，
		// 重复 kid 会让轮换窗口内新旧公钥不可区分。
		var kid string
		if err := json.Unmarshal(key["kid"], &kid); err != nil || strings.TrimSpace(kid) == "" {
			return KeySet{}, ErrInvalidJWKS
		}
		if _, dup := seenKID[kid]; dup {
			return KeySet{}, ErrInvalidJWKS
		}
		seenKID[kid] = struct{}{}
	}
	return set, nil
}

// KeySetProvider 按机器人查询当前生效的验签公钥。
type KeySetProvider interface {
	Current(robotID string) (KeySet, error)
}

// KeySetRepository 读写公钥集合及其激活版本。
type KeySetRepository interface {
	Put(KeySet) error
	Current(robotID string) (KeySet, error)
}

// KeySetStatus 是公钥集合的生命周期状态，与 robot_gateway_keyset.status 一致。
type KeySetStatus string

const (
	// KeySetProvisioning 已预置、尚未收到网关 auth.keys 回执。
	KeySetProvisioning KeySetStatus = "provisioning"
	// KeySetActive 当前生效，正在向该设备下发。
	KeySetActive KeySetStatus = "active"
	// KeySetRetired 轮换后退役，仅保留用于审计回溯。
	KeySetRetired KeySetStatus = "retired"
	// KeySetRevoked 被全量吊销，不再下发给该设备。
	KeySetRevoked KeySetStatus = "revoked"
)

// KeySetVersion 是公钥集合的只读视图（不含 JWKS 本体）。
//
// 管理面只需要版本与状态：JWKS 已含全部公钥，但回显完整 JWKS 会让
// 「查看版本」变成「导出公钥」，超出 robot:keys:read 的授权意图。
type KeySetVersion struct {
	RobotID   string
	Version   string
	Status    KeySetStatus
	CreatedAt time.Time
}

// KeySetVersionRepository 提供公钥集合版本的只读查询与状态变更。
//
// 与 KeySetRepository 分开：写入路径（预置 / 激活 / 吊销）只有应用层需要，
// 管理面只读；合并成一个接口会让 handler 能直接改状态，绕过 provisioner 的校验。
type KeySetVersionRepository interface {
	// Versions 返回该设备的全部版本，按创建时间倒序。
	Versions(ctx context.Context, robotID string) ([]KeySetVersion, error)
}
