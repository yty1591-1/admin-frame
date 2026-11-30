// Package config 是文件中心（filestore）域的配置结构与启动期校验。
//
// 键名统一为 filestore.*，与基础设施层的 storage.*（驱动、连接参数、桶映射）
// 明确分离：storage.* 描述「怎么连对象存储」，filestore.* 描述「业务允许多大、
// 存多久、怎么治理」。二者混用会让「哪个键控制业务、哪个控制连接」无法判定。
//
// 本包只声明结构与规则，不读取任何来源；取值由 cmd/internal/appconfig 的
// 统一装载器按「配置中心快照 > 文件 > 代码默认值」注入（CFG-04）。
package config
