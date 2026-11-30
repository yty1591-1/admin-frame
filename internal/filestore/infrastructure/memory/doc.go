// Package memory 提供文件中心的内存仓储实现。
//
// 用途有二：本地 / 测试环境（无 MySQL）装配，以及 app 层用例的单测基座
// （TEST-02）。语义必须与 MySQL 实现一一对齐——特别是「所有读取强制带
// tenant_id」「Reserve 的原子性与超限回滚」，否则单测会掩盖真实越权与
// 并发穿透（docs/design/filestore/filestore.md §8.2）。
package memory
