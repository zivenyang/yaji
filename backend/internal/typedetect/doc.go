// Package typedetect 提供作品类型自动识别的纯函数。
//
// 识别顺序遵循 docs/publish-model-redesign.md §3.3.7：
//  1. 用户/Agent 显式指定（DetectWithUser，调用方在请求里带 kind 时使用）；
//  2. yaji-package.json 的 kind（Detect 的 Manifest 入参）；
//  3. 原生标识文件（SKILL.md → skill、MCP 描述 → mcp、插件 manifest → plugin、根 index.html → site）；
//  4. 文件构成（单文档 → doc/single、多文档 → doc/collection、提示词文件 → prompt）；
//  5. 兜底（无可读文档、无明确标识 → bundle）。
//
// 多个冲突标识不静默选一个：返回 Ambiguous 结构，由调用方只问一个最小问题。
// 本包不依赖 handler、数据库与网络，文件内容只需按需提供。
package typedetect
