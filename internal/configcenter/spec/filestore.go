package spec

import "github.com/admin-frame/admin-frame/internal/configcenter/domain"

// NamespaceFilestore 是文件中心（ADR-0020）配置命名空间。
//
// 键名用 filestore.* 而不是 storage.*：后者已被基础设施层占用
// （storage.driver / storage.s3.* / storage.buckets.*），混用会让
// 「哪个键控制业务、哪个控制连接」变得不可判定。
const NamespaceFilestore = "filestore"

// hotReload 把键标为可热更（ReloadMode=hot、Reloadable=true）。
//
// 文件中心除 enabled / bucket 外的键都是运行期阈值（上限、TTL、批大小），
// 改后下一次请求即生效，不需要重启；而 enabled 决定路由是否存在、
// bucket 决定写入哪个桶，二者改动需要重新装配存储，因此保持启动期读取。
func hotReload(spec domain.KeySpec) domain.KeySpec {
	spec.ReloadMode = domain.ReloadHot
	spec.Reloadable = true
	return spec
}

func filestoreKeySpecs() []domain.KeySpec {
	keys := namespaceSpecs{namespace: NamespaceFilestore, owner: "team-platform"}
	return []domain.KeySpec{
		// 启停与桶选择：启动期读取。
		keys.boolean("filestore.enabled", false, "是否启用文件中心；未启用时不注册 files 路由（404）"),
		keys.str("filestore.bucket", "", "命名桶名；空表示用 default，须存在于 storage.buckets"),

		// 大小与分片：热更。
		hotReload(keys.integerMin("filestore.max_file_bytes", 1<<30, 1,
			"单文件全局硬上限（字节），默认 1 GiB；须不大于 storage.max_object_bytes")),
		hotReload(keys.integerMin("filestore.single_put_max_bytes", 16<<20, 0,
			"单次 POST Policy 上传上限（字节），默认 16 MiB；0 表示禁用单次路径，全部走分片")),
		hotReload(keys.integerMin("filestore.part_size_bytes", 8<<20, 5<<20,
			"分片大小（字节），默认 8 MiB；不得小于 5 MiB（S3 协议硬约束）")),
		hotReload(keys.duration("filestore.multipart_ttl", "24h", "分片会话租约；超时后 AbortMultipart")),

		// 票据与下载：热更。
		hotReload(keys.duration("filestore.ticket_ttl", "15m", "上传票据与 POST Policy 有效期")),
		hotReload(keys.duration("filestore.download_ttl", "5m", "下载地址（PresignGet）有效期")),

		// 回收站与配额：热更。
		hotReload(keys.integerMin("filestore.trash_retention_days", 30, 0,
			"回收站保留天数；0 表示删除即物理清除，不留回收站")),
		hotReload(keys.boolean("filestore.quota_enforced", true,
			"是否强制配额；false 时只统计用量不拒绝上传，仅供灰度与排障")),

		// sweep 治理：热更。
		hotReload(keys.integerMin("filestore.sweep.batch_size", 200, 1, "sweep 单批处理条数上限")),
		hotReload(keys.duration("filestore.sweep.interval", "10m", "sweep 执行间隔")),

		// 类别白名单：启动期读取。
		//
		// 不标热更有两个硬理由：一是值为 JSON 数组，热更视图不支持 JSON 类型
		// （无法在构建期做廉价校验）；二是缩减白名单后，已存在的历史对象仍需
		// 可下载，属于需要同时调整读取逻辑的结构性变更，不是纯粹调阈值。
		keys.json("filestore.allowed_categories",
			`["avatar","attachment","contract","receipt","export"]`,
			"启用的文件类别白名单；不在列表内的类别上传即拒绝"),
	}
}
