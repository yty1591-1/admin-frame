// Package dependency 是外部依赖的统一注册表（ENT-13）：
// 按依赖名登记超时 / 重试 / 熔断参数，产出带指标的执行包装。
//
// 目标（关闭判据）：下游故障快速失败（熔断 + 超时）；依赖指标可见
// （dependency_call_total / dependency_retry_total）。
//
// 使用约束：
//   - 每个出站依赖在装配期登记一次（Spec 名全局唯一，低基数——指标标签）；
//   - 调用方经 Caller.Do 执行，禁止绕过注册表直连出站客户端
//     （check-deps.sh 门禁守护新增引用）；
//   - 重试只用于幂等安全的方法（GET / 状态推进类），非幂等调用
//     显式传 NoRetry——注册表不猜语义；
//   - HTTP 依赖经 Registry.HTTP 构造：请求级重试复用 pkg/httpclient 的
//     退避与 Retry-After 语义，超时 / 重试 / 熔断 / 指标口径与本表一致；
//   - 受 import 方向约束的下游驱动由装配层注入注册表客户端：SAML、OAuth
//     与 pkg/sms 已注入；pkg/push 尚未装配生产驱动，接入时按同一方式注入；
//     vault 在配置解析期执行（注册表尚未构造），仍直连 pkg/httpclient 并
//     接受 check-deps 守护。
package dependency
