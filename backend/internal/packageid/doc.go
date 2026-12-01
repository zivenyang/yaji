// Package packageid 提供雅集包标识相关的纯函数：标题转 slug（离线中文拼音）、
// slug/owner 校验与规范化、同 owner 重名去重与候选建议、`@owner/slug[@version]`
// 引用解析，以及由调用方注入数据的墓碑/别名判定。
//
// 本包不依赖任何 handler、数据库或网络：拼音词典与保留名表都编译进二进制，
// 调用方只需提供“同 owner 已占用的名字”等外部事实即可。
//
// 设计依据：docs/artifact-registry.md §0（包标识语法、拼音、重名、保留名、解析）
// 与 docs/publish-model-redesign.md §3.3.6。
package packageid
