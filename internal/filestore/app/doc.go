// Package app 是文件中心的用例层（docs/design/filestore/filestore.md §5）。
//
// 职责：编排「票据签发 → 客户端直传 → 确认登记 → 下载 → 删除 → 恢复」，
// 并在此层落实三件领域层做不到的事：
//
//  1. 租户与数据范围：tenant_id 一律取自认证主体，自始至终不接受请求体；
//     `authz` 的 self 范围在这里用 OwnerID 比对落实（领域层只做租户级判定）；
//  2. 配额预占与校正：票据签出即预占，complete 按实际大小校正，purge 释放；
//  3. 审计发射：file.* 事件在这里发，且**不含 filename 与签名 URL**（SEC-05）。
//
// 本包只依赖 domain 端口，不 import 任何基础设施或 transport 包，
// 因此可以在没有 MySQL 与对象存储的情况下测全部用例（TEST-02）。
package app
