// Package domain 是文件中心（filestore）的领域层：聚合、状态机、键规范、
// 内容策略与端口。
//
// 本层只依赖标准库；仓储、对象存储、配额上限与时钟都通过端口注入
// （见 ports.go）。这样领域规则可以在没有 MySQL 与对象存储的环境下
// 完整测试（TEST-02），也保证 transport 不会因 import 领域层而拖入基础设施。
package domain
