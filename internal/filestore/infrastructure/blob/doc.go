// Package blob 把 pkg/storage.Store 适配为 filestore 领域端口（domain.BlobStore）。
//
// 存在的唯一理由：错误语义转换与能力探测。`pkg/storage` 的错误措辞
// （`storage: not found` / `storage: too large` / `storage: unsupported`）
// 是库层语言，不得泄漏到 transport——否则客户端会看到基础设施方言
// （docs/design/filestore/filestore.md §7.3）。本适配层把它们统一翻译为 domain 哨兵错误。
//
// 能力探测在这里一次完成：PostPolicy / PartPresigner / PartLister 都是
// 可选接口，缺任何一项都必须在**装配期**失败，而不是在用户上传到一半时
// 才发现（ADR-0020 决策 10：不允许「配了 1 GiB 但驱动不支持」的静默降级）。
package blob
