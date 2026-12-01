package analytics

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

// 事件类型（docs/api-contract.md §10.8 与设计 §3.8.3）。
const (
	EventWorkView       = "work.view"
	EventVersionPreview = "version.preview"
	EventVersionInstall = "version.install"
	EventWorkFork       = "work.fork"
)

var eventTypes = map[string]struct{}{
	EventWorkView:       {},
	EventVersionPreview: {},
	EventVersionInstall: {},
	EventWorkFork:       {},
}

// IsValidEventType 判断事件类型是否受支持。
func IsValidEventType(eventType string) bool {
	_, ok := eventTypes[eventType]
	return ok
}

// ValidEventTypes 返回受支持的事件类型（固定顺序）。
func ValidEventTypes() []string {
	return []string{EventWorkView, EventVersionPreview, EventVersionInstall, EventWorkFork}
}

// visitorKeyBytes 是 HMAC 截断长度：16 字节（32 位十六进制），足够去重且不可逆。
const visitorKeyBytes = 16

// VisitorKey 计算去重访客键（P1-12 / §3.8.2）。
//
//   - 登录用户：只用 userId + UTC 日期（不混 IP/UA），同一天跨设备/网络仍去重；
//   - 匿名访客：用 ip + userAgent + UTC 日期，不写原始值；
//   - 日期参与哈希，跨天得到不同键（按天去重）。
//
// 返回值不含原始 IP/UA/用户 ID，库中只存该摘要。
func VisitorKey(instanceSecret, actorID, ip, userAgent string, day time.Time) string {
	date := utcDay(day).Format("2006-01-02")
	mac := hmac.New(sha256.New, []byte(instanceSecret))
	// 用 0x00 分隔字段，避免拼接歧义。
	if actorID != "" {
		// 登录访客键固定 userId+日期，不混 IP/UA（§3.8.2；隐私与跨设备去重）。
		mac.Write([]byte("user"))
		mac.Write([]byte{0})
		mac.Write([]byte(actorID))
		mac.Write([]byte{0})
		mac.Write([]byte(date))
	} else {
		mac.Write([]byte("anon"))
		mac.Write([]byte{0})
		mac.Write([]byte(ip))
		mac.Write([]byte{0})
		mac.Write([]byte(userAgent))
		mac.Write([]byte{0})
		mac.Write([]byte(date))
	}
	sum := mac.Sum(nil)
	return hex.EncodeToString(sum[:visitorKeyBytes])
}

// utcDay 取 UTC 自然日零时。
func utcDay(t time.Time) time.Time {
	return time.Date(t.UTC().Year(), t.UTC().Month(), t.UTC().Day(), 0, 0, 0, 0, time.UTC)
}

// bucketDate 返回去重表的 bucket_date（UTC 自然日，格式 YYYY-MM-DD）。
func bucketDate(day time.Time) string { return utcDay(day).Format("2006-01-02") }

// viewBucketKey 返回浏览事件的 30 分钟槽键（YYYY-MM-DDTHH:MM，UTC，向下取整）。
func viewBucketKey(now time.Time) string {
	now = now.UTC()
	minute := (now.Minute() / 30) * 30
	return fmt.Sprintf("%sT%02d:%02d", bucketDate(now), now.Hour(), minute)
}

// 明显 bot / 预取 UA 黑名单（宁少勿多，设计 §3.8.2）。
var botUserAgentTokens = []string{
	"bot", "crawler", "spider", "slurp", "headlesschrome", "phantomjs",
	"prefetch", "prerender", "facebookexternalhit", "scrapy", "curl/", "wget/",
}

// IsBotUserAgent 判断 UA 是否命中明显 bot/预取黑名单（小写包含匹配）。
func IsBotUserAgent(userAgent string) bool {
	lower := strings.ToLower(userAgent)
	for _, token := range botUserAgentTokens {
		if strings.Contains(lower, token) {
			return true
		}
	}
	return false
}

// IsTrackableRequest 过滤不应计数的事件请求：HEAD、明显 bot UA、
// Sec-Purpose/Purpose 为 prefetch/prerender 的预取请求。
func IsTrackableRequest(method, userAgent, purpose string) bool {
	if strings.EqualFold(strings.TrimSpace(method), "HEAD") {
		return false
	}
	if IsBotUserAgent(userAgent) {
		return false
	}
	purpose = strings.ToLower(strings.TrimSpace(purpose))
	if strings.Contains(purpose, "prefetch") || strings.Contains(purpose, "prerender") {
		return false
	}
	return true
}

// Event 是一次待记录事件的全部输入。IP/UserAgent 只用于计算 visitor key，不写库。
type Event struct {
	Type       string    // work.view / version.preview / version.install / work.fork
	WorkID     string    // 作品 ID（必填）
	VersionID  string    // 预览/安装事件必填
	OwnerID    string    // 作品所有者 ID，用于排除自浏览
	ActorID    string    // 登录用户 ID；匿名为空
	ActorAdmin bool      // 管理员事件不计入统计
	IP         string    // 客户端 IP（仅内存参与 HMAC）
	UserAgent  string    // UA（仅内存参与 HMAC）
	Method     string    // HTTP 方法
	Purpose    string    // Sec-Purpose / Purpose 头
	Surface    string    // X-Yaji-Surface 头（浏览仅计 web）
	SameOrigin bool      // 浏览请求 Origin/Referer 是否同源
	Source     string    // 统计来源：web/mcp/agent/direct 等，仅存短枚举
	Now        time.Time // 事件发生时间；零值取当前 UTC 时间
}

// Decision 是纯去重判定结果；RecordTx 只在该结果 Record=true 时写库。
type Decision struct {
	Record     bool
	VisitorKey string
	BucketKey  string
	BucketDate string
	Now        time.Time
	Reason     string // 不记录时的中文原因（便于日志排查）
}

// Decide 计算事件是否应记录以及去重键（纯函数，不写库、不联网）。
//
// 规则（§3.8.2）：
//   - 只接受四种事件类型；
//   - HEAD、明显 bot、Sec-Purpose: prefetch/prerender 不计数；
//   - 所有者自己的浏览/下载、管理员预览不计数；
//   - 浏览量只计 web 详情请求（X-Yaji-Surface: web 且同源）；
//   - 浏览去重窗口为 30 分钟；预览/安装/Fork 按自然日去重；
//   - visitor key 按 UTC 自然日计算，不含原始 IP/UA。
func Decide(instanceSecret string, ev Event) Decision {
	now := ev.Now
	if now.IsZero() {
		now = time.Now()
	}
	now = now.UTC()
	dec := Decision{Now: now, BucketDate: bucketDate(now)}
	skip := func(reason string) Decision {
		dec.Record = false
		dec.Reason = reason
		return dec
	}
	if !IsValidEventType(ev.Type) {
		return skip("未知事件类型")
	}
	if strings.TrimSpace(ev.WorkID) == "" {
		return skip("缺少作品 ID")
	}
	if !IsTrackableRequest(ev.Method, ev.UserAgent, ev.Purpose) {
		return skip("HEAD/bot/预取请求不计数")
	}
	if ev.ActorID != "" && (ev.ActorID == ev.OwnerID || ev.ActorAdmin) {
		return skip("所有者或管理员事件不计数")
	}
	switch ev.Type {
	case EventWorkView:
		if !strings.EqualFold(strings.TrimSpace(ev.Surface), "web") {
			return skip("浏览量只统计 Web 详情请求")
		}
		if !ev.SameOrigin {
			return skip("浏览请求 Origin/Referer 不同源")
		}
		dec.BucketKey = viewBucketKey(now)
	case EventVersionPreview, EventVersionInstall:
		if strings.TrimSpace(ev.VersionID) == "" {
			return skip("预览/安装事件缺少版本 ID")
		}
		dec.BucketKey = bucketDate(now)
	case EventWorkFork:
		dec.BucketKey = bucketDate(now)
	}
	dec.VisitorKey = VisitorKey(instanceSecret, ev.ActorID, ev.IP, ev.UserAgent, now)
	dec.Record = true
	return dec
}
