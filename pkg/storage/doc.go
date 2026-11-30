// Package storage 提供模块化对象存储：统一契约 + 可插拔多云驱动。
//
// 设计边界（对齐 SEC / REL / 架构基础设施适配）：
//   - 业务只依赖 Store / Presigner；通过 storage.Open + Driver 切换后端
//   - 内置 memory / local；云驱动为可选子包：s3、oss、cos、obs（blank-import 注册）
//   - 阿里云 / 腾讯云 / 华为云 / AWS / MinIO 等均为可选项；L1 优先 S3 兼容协议
//   - Key 须含租户等隔离维度；禁止路径穿越；日志不得打印签名 URL 密钥查询串（SEC-05）
//   - Put 可配置大小上限（REL）；Presign 由支持的驱动实现
//
// 可选能力一律用「能力接口 + As* 探测」表达，而非在 Store 上堆方法：
//
//	Presigner        预签名 GET/PUT
//	MultipartUploader 服务端流式分片上传（body 经后端）
//	PartPresigner    分片直传签名（body 不经后端）
//	PartLister       列举已上传分片（complete 前校验大小）
//	PostPolicySigner POST Policy 表单直传（大小在传输前硬限）
//	Copier           服务端复制
//	LifecycleManager 桶级生命周期
//
// 探测函数（AsPresigner / AsPostPolicy / AsPartPresigner / AsPartLister /
// AsCopier / AsMultipart / AsLifecycle）对 PrefixStore 会穿透到内层，
// 因此「包装后假装支持」不会发生。反过来，驱动**不实现**某能力时应让方法
// 缺失，而不要返回 ErrUnsupported —— 后者会让探测返回 true，把错误推迟到调用期。
//
// 典型用法：
//
//	import _ "github.com/admin-frame/admin-frame/pkg/storage/s3"
//	import _ "github.com/admin-frame/admin-frame/pkg/storage/oss"
//
//	store, err := storage.Open(ctx, storage.Config{Driver: "oss", S3: storage.S3Config{...}})
//	info, err := store.Put(ctx, storage.MustJoin("m1", "a.pdf"), body, storage.PutOptions{})
//
// 云驱动规划见 docs/design/storage/storage-s3-oss.md；直传设计见 docs/adr/0020。
package storage
