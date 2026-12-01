// Package analytics 实现 P1 运营统计的服务端采集：匿名访客键、去重窗口、
// owner/admin 与 bot/预取过滤、原始事件与首次计数递增。
//
// 设计依据：docs/publish-model-redesign.md §3.8/§4.7 与 docs/api-contract.md §10.5/§10.8。
// 隐私边界：原始 IP、User-Agent、Cookie、Bearer 只在内存中参与 HMAC 计算，
// 绝不写库；库中只有截断后的 visitor_key、聚合计数与不含来源 URL 的事件行。
//
// 接线方式（由 backend-publish 在详情/下载/Fork handler 调用）：
//
//	secret := cfg.SessionSecret // 或独立实例密钥
//	ev := analytics.Event{Type: analytics.EventWorkView, WorkID: w.ID, OwnerID: w.OwnerID,
//	    ActorID: actorID, ActorAdmin: isAdmin, IP: clientIP, UserAgent: r.UserAgent(),
//	    Method: r.Method, Purpose: r.Header.Get("Sec-Purpose"), Surface: r.Header.Get("X-Yaji-Surface"),
//	    SameOrigin: sameOrigin, Source: "web", Now: time.Now()}
//	// 失败只记日志，不影响主流程：
//	analytics.SafeRecord(r.Context(), s.Store, s.Cfg.SessionSecret, ev, s.logger)
package analytics
