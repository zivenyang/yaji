package legaldoc

import (
	"encoding/json"
	"regexp"
	"strings"
)

// 这些句子来自 Apache/MPL/BSD 等协议正文，不是版权持有人。
// 必须在服务端丢弃，不能只靠 Web 展示层清洗：Registry、MCP 与 API 都会暴露版权快照。
var copyrightBoilerplatePatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)notice that is included in or attached to`),
	regexp.MustCompile(`(?i)license to reproduce, prepare derivative works`),
	regexp.MustCompile(`(?i)you must retain, in the source form`),
	regexp.MustCompile(`(?i)copyright owner or entity authorized`),
	regexp.MustCompile(`(?i)software distributed under the license is distributed`),
	regexp.MustCompile(`(?i)http://www\.apache\.org/licenses`),
	regexp.MustCompile(`(?i)\[yyyy\]`),
	regexp.MustCompile(`(?i)\[name of copyright owner\]`),
	regexp.MustCompile(`(?i)^copyright\s+(?:notice|owner|holders?)\b`),
}

// IsBoilerplateCopyrightText 判断版权持有人/展示文本是否只是协议样板。
func IsBoilerplateCopyrightText(value string) bool {
	text := strings.TrimSpace(value)
	if text == "" {
		return false
	}
	for _, re := range copyrightBoilerplatePatterns {
		if re.MatchString(text) {
			return true
		}
	}
	return false
}

// SanitizeCopyright 清洗协议正文误命中的样板版权；全部清空时 ok=false。
func SanitizeCopyright(c Copyright) (Copyright, bool) {
	if IsBoilerplateCopyrightText(c.Holder) {
		c.Holder = ""
	}
	if IsBoilerplateCopyrightText(c.Notice) {
		c.Notice = ""
	}
	if strings.ContainsAny(c.Years, "[]") || strings.Contains(strings.ToLower(c.Years), "yyyy") {
		c.Years = ""
	}
	c.Holder = strings.TrimSpace(c.Holder)
	c.Years = strings.TrimSpace(c.Years)
	c.Notice = strings.TrimSpace(c.Notice)
	if c.Holder == "" && c.Years == "" && c.Notice == "" {
		return Copyright{}, false
	}
	return c, true
}

// SanitizeCopyrightJSON 用于旧版本快照的读时清洗；空值返回 nil。
func SanitizeCopyrightJSON(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	var c Copyright
	if err := json.Unmarshal(raw, &c); err != nil {
		return raw
	}
	clean, ok := SanitizeCopyright(c)
	if !ok {
		return nil
	}
	if clean.Holder == c.Holder && clean.Years == c.Years && clean.Notice == c.Notice {
		return raw
	}
	body, err := json.Marshal(clean)
	if err != nil {
		return raw
	}
	return body
}
