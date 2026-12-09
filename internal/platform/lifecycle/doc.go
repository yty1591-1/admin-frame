// Package lifecycle 提供进程级后台任务的收集与启动。
//
// 本包负责收集装配期注册的后台任务，并在进程启动后统一启动、取消和等待；
// 不承载任务业务逻辑。
package lifecycle
