package api

// 类型化领域结果（P2-2 / AR-5）。
//
// 应用层一次产生 outcome.kind（applied 或 pending_approval）及适用的 approvalId、
// visibility、版本或 Issue 引用；HTTP 200/202 与 MCP structuredContent 都由同一
// 结果投影，不从内部 HTTP 状态或随意提取 JSON 字段反推领域结果。

// domainOutcome 生成领域结果对象；nil 字段不写入，避免把“未发生”表达成 null。
func domainOutcome(kind string, fields map[string]any) map[string]any {
	out := map[string]any{"kind": kind}
	for k, v := range fields {
		if v != nil {
			out[k] = v
		}
	}
	return out
}

// managementOutcomeSchema 是发布/可见性/Issue resolve 的 outputSchema：
// 只声明稳定字段，允许历史工具结果继续附带旧字段（additionalProperties=true），
// 结构化业务错误（code/message/details/nextSteps）也满足该 schema。
func managementOutcomeSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": true,
		"properties": map[string]any{
			"status": map[string]any{"type": "string"},
			"outcome": map[string]any{
				"type":                 "object",
				"additionalProperties": true,
				"required":             []string{"kind"},
				"properties": map[string]any{
					"kind":             map[string]any{"type": "string", "enum": []string{"applied", "pending_approval"}},
					"approvalId":       map[string]any{"type": "string"},
					"visibility":       map[string]any{"type": "string"},
					"workId":           map[string]any{"type": "string"},
					"versionId":        map[string]any{"type": "string"},
					"issueId":          map[string]any{"type": "string"},
					"state":            map[string]any{"type": "string"},
					"stateReason":      map[string]any{"type": "string"},
					"fixedVersionId":   map[string]any{"type": "string"},
					"idempotentReplay": map[string]any{"type": "boolean"},
				},
			},
		},
	}
}
