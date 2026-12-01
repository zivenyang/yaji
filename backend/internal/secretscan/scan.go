// Package secretscan 提供同步、高置信度的凭据扫描（P1 独立评审整改 P1-04）。
//
// 设计依据：docs/publish-model-redesign.md §3.3.2「高置信度密钥/令牌/私钥：
// 公开作品阻断、私有作品警告」。本包只做保守的模式匹配，宁少勿多：
//   - 私钥块、主流平台 token、明显的赋值形式凭据；
//   - 只返回路径/行号/类型/脱敏摘要，绝不返回秘密原文；
//   - 不做网络请求、不执行文件内容、不落盘。
package secretscan

import (
	"bytes"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

// Severity 表示命中级别：block 在公开作品上阻断，warn 仅提示。
type Severity string

const (
	SeverityBlock Severity = "block"
	SeverityWarn  Severity = "warn"
)

// Finding 是一条扫描结果。Snippet 仅保留前缀（已脱敏），不包含完整秘密。
type Finding struct {
	Code     string   `json:"code"`
	Severity Severity `json:"severity"`
	Path     string   `json:"path"`
	Line     int      `json:"line"`
	Message  string   `json:"message"`
	Snippet  string   `json:"snippet,omitempty"`
}

// File 是待扫描文件；Data 为原始字节。
type File struct {
	Path string
	Data []byte
}

// Result 是整包扫描结果。
type Result struct {
	Findings []Finding `json:"findings"`
	Blocked  bool      `json:"blocked"`
	Warned   bool      `json:"warned"`
}

const maxScanBytes = 2 << 20 // 单文件上限 2MiB，避免大二进制拖慢发布

type pattern struct {
	code     string
	severity Severity
	message  string
	re       *regexp.Regexp
}

var patterns = []pattern{
	{
		code: "private_key", severity: SeverityBlock,
		message: "疑似私钥内容（公开作品必须移除）",
		re:      regexp.MustCompile(`-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----`),
	},
	{
		code: "aws_access_key", severity: SeverityBlock,
		message: "疑似 AWS 访问密钥",
		re:      regexp.MustCompile(`\b(?:AKIA|ASIA|AGPA|AIDA|AROA)[0-9A-Z]{16}\b`),
	},
	{
		code: "github_token", severity: SeverityBlock,
		message: "疑似 GitHub 访问令牌",
		re:      regexp.MustCompile(`\bgh[pousr]_[A-Za-z0-9]{36,}\b`),
	},
	{
		code: "gitlab_token", severity: SeverityBlock,
		message: "疑似 GitLab 访问令牌",
		re:      regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}\b`),
	},
	{
		code: "slack_token", severity: SeverityBlock,
		message: "疑似 Slack 令牌",
		re:      regexp.MustCompile(`\bxox[baprs]-[A-Za-z0-9-]{10,}\b`),
	},
	{
		code: "bearer_token", severity: SeverityWarn,
		message: "疑似硬编码 Bearer 令牌",
		re:      regexp.MustCompile(`(?i)\bauthorization\s*[:=]\s*["']?bearer\s+[A-Za-z0-9._~+/-]{20,}`),
	},
	{
		code: "generic_secret_assignment", severity: SeverityWarn,
		message: "疑似硬编码密钥/口令（请人工确认）",
		re:      regexp.MustCompile(`(?i)\b(?:api[_-]?key|secret[_-]?key|access[_-]?token|client[_-]?secret|private[_-]?token|password)\b\s*[:=]\s*["'][A-Za-z0-9._~+/-]{16,}["']`),
	},
}

// Scan 扫描文件清单。只处理 UTF-8 文本且不超过 maxScanBytes；二进制/超限文件跳过。
func Scan(files []File) Result {
	var out Result
	for _, f := range files {
		if len(f.Data) == 0 || len(f.Data) > maxScanBytes || !utf8.Valid(f.Data) || bytes.IndexByte(f.Data, 0) >= 0 {
			continue
		}
		text := string(f.Data)
		for _, p := range patterns {
			locs := p.re.FindAllStringIndex(text, 8)
			for _, loc := range locs {
				line := 1 + strings.Count(text[:loc[0]], "\n")
				finding := Finding{
					Code: p.code, Severity: p.severity, Path: f.Path, Line: line,
					Message: p.message, Snippet: redact(text[loc[0]:loc[1]]),
				}
				out.Findings = append(out.Findings, finding)
				if finding.Severity == SeverityBlock {
					out.Blocked = true
				} else {
					out.Warned = true
				}
			}
		}
	}
	sort.SliceStable(out.Findings, func(i, j int) bool {
		if out.Findings[i].Path != out.Findings[j].Path {
			return out.Findings[i].Path < out.Findings[j].Path
		}
		return out.Findings[i].Line < out.Findings[j].Line
	})
	return out
}

// redact 只保留类型前缀，遮蔽秘密主体：避免错误响应/审计/日志泄露凭据。
func redact(s string) string {
	s = strings.TrimSpace(s)
	if len(s) <= 12 {
		return s[:min(4, len(s))] + "…"
	}
	// 私钥头没有秘密主体，可整段展示；其余只保留前 8 字符。
	if strings.HasPrefix(s, "-----BEGIN") {
		return s
	}
	return s[:8] + "…(已脱敏)"
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
