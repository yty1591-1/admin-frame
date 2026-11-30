package domain

import "errors"

// 领域哨兵错误，供 app 层用 errors.Is 识别后翻译成业务码（docs/design/filestore/filestore.md §7.3）。
//
// 这些错误是「业务语义」而不是「基础设施措辞」：`pkg/storage` 的
// ErrNotFound / ErrTooLarge / ErrUnsupported 必须在 infrastructure/blob
// 适配层转换成本域错误，不得泄漏到 transport——否则客户端会看到
// `storage: not found` 这类措辞。
var (
	// ErrNotFound 对象或票据不存在，或不属于当前租户 / 主体。
	//
	// 越权与不存在共用同一哨兵是刻意的：对外统一 40400，避免持有
	// storage:object:read 的账号枚举他人文件是否存在（SEC-05）。
	ErrNotFound = errors.New("filestore: not found")

	// ErrConflict 状态迁移非法、票据已被使用、对象尚未上传。
	ErrConflict = errors.New("filestore: state conflict")

	// ErrInvalidArgument 参数非法（类别、扩展名、文件名、大小越界等）。
	ErrInvalidArgument = errors.New("filestore: invalid argument")

	// ErrTypeRejected 类型 / 扩展名 / MIME / 魔数不在白名单内。
	//
	// 与 ErrInvalidArgument 分开：前者是「你传了不允许的类型」，后者是
	// 「请求本身不合法」；审计要记 file.upload_rejected(reason=type)。
	ErrTypeRejected = errors.New("filestore: content type rejected")

	// ErrSizeRejected 声明大小或实际上传大小超出上限。
	ErrSizeRejected = errors.New("filestore: size rejected")

	// ErrQuotaExceeded 租户存储配额耗尽（对外 42900）。
	ErrQuotaExceeded = errors.New("filestore: storage quota exceeded")

	// ErrObjectMissing 票据有效但对象尚未上传到桶（对外 40900，可重试）。
	ErrObjectMissing = errors.New("filestore: object not uploaded yet")

	// ErrStorageUnavailable 对象存储不可用（对外 50300）。
	ErrStorageUnavailable = errors.New("filestore: object storage unavailable")
)
