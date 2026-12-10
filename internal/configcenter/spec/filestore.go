package spec

import (
	"github.com/admin-frame/admin-frame/internal/configcenter/domain"
	filestoreconfig "github.com/admin-frame/admin-frame/internal/filestore/config"
)

// NamespaceFilestore 是文件中心（ADR-0020）配置命名空间。
//
// 键名用 filestore.* 而不是 storage.*：后者已被基础设施层占用
// （storage.driver / storage.s3.* / storage.buckets.*），混用会让
// 「哪个键控制业务、哪个控制连接」变得不可判定。
const NamespaceFilestore = "filestore"

// filestoreKeySpecs adapts declarations owned by the filestore module.
func filestoreKeySpecs() []domain.KeySpec {
	return adaptFields(filestoreconfig.FieldSpecs())
}
