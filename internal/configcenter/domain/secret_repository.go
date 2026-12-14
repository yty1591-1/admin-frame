package domain

import (
	"context"
	"time"
)

// SecretRepository 是业务密钥与版本的持久化端口。
//
// 列表方法不得返回密文列；GetVersion 仅供解密路径使用。
type SecretRepository interface {
	Create(ctx context.Context, secret Secret, version SecretVersion) error
	GetByID(ctx context.Context, id int64) (Secret, error)
	GetByName(ctx context.Context, env, namespace, name string) (Secret, error)
	List(ctx context.Context, env, namespace string, status SecretStatus, limit, offset int) ([]Secret, int, error)
	// CountByEnv 统计某环境下指定状态的密钥数量，跨命名空间。status 为空时统计全部。
	CountByEnv(ctx context.Context, env string, status SecretStatus) (int, error)
	// LastRotatedAt 返回版本号大于 1 的最新版本创建时间。未轮换的密钥不出现在结果中。
	LastRotatedAt(ctx context.Context, ids []int64) (map[int64]time.Time, error)
	UpdateCAS(ctx context.Context, secret Secret, expectedVersion int64) error
	AppendVersion(ctx context.Context, version SecretVersion) error
	GetVersion(ctx context.Context, secretID, version int64) (SecretVersion, error)
	ListVersions(ctx context.Context, secretID int64, limit, offset int) ([]SecretVersion, int, error)
	UpdateVersionStatus(ctx context.Context, secretID, version int64, from, to SecretVersionStatus, at time.Time) error
}

// SecretGrantRepository 是服务授权持久化端口。
type SecretGrantRepository interface {
	Create(ctx context.Context, grant SecretGrant) error
	GetByID(ctx context.Context, id int64) (SecretGrant, error)
	ListBySecret(ctx context.Context, secretID int64) ([]SecretGrant, error)
	FindActive(ctx context.Context, env, namespace, serviceIdentity string, secretID int64, now time.Time) (SecretGrant, error)
	Revoke(ctx context.Context, id int64, at time.Time) error
}

// SecretAccessRepository 可选：解析访问投影；MVP 可用内存环形缓冲。
type SecretAccessRepository interface {
	Append(ctx context.Context, access SecretAccess) error
	ListBySecretName(ctx context.Context, env, namespace, name string, limit, offset int) ([]SecretAccess, int, error)
}
