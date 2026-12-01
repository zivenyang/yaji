package analytics

import (
	"context"
	"log/slog"
	"time"

	"yaji/internal/db"
	"yaji/internal/ids"
)

// Result 是一次事件记录的结果。
type Result struct {
	Recorded   bool   // 是否首次写入（去重窗口内重复事件为 false）
	EventID    string // 首次写入时的 analytics_events.id
	VisitorKey string // 截断后的匿名访客键
	BucketKey  string // 去重桶键（30 分钟槽或自然日）
	BucketDate string // 去重日期（YYYY-MM-DD，UTC）
	Reason     string // 未记录原因
}

// RecordTx 在当前数据库连接/事务上记录事件；调用方已有事务时使用本函数，
// 否则用 Record 自动包一层事务。
//
// 流程（§3.8.2）：
//  1. 纯函数 Decide 判定是否需要记录；
//  2. INSERT analytics_seen ... ON CONFLICT DO NOTHING，RowsAffected=0 表示窗口内重复；
//  3. 首次写入时 INSERT analytics_events（只存 visitor_key，不存 IP/UA）；
//  4. 浏览/安装事件首次记录时同事务递增 works.view_count / install_count。
//
// 返回 error 由调用方忽略并记日志（统计失败不阻断主流程，见 SafeRecord）。
func RecordTx(ctx context.Context, q db.Queryer, instanceSecret string, ev Event) (Result, error) {
	dec := Decide(instanceSecret, ev)
	result := Result{
		VisitorKey: dec.VisitorKey,
		BucketKey:  dec.BucketKey,
		BucketDate: dec.BucketDate,
		Reason:     dec.Reason,
	}
	if !dec.Record {
		return result, nil
	}
	// 浏览去重固定 work 维度（P1-12）：A/A/B 跨版本在同一 30 分钟槽只算 1 次，
	// 因此 analytics_seen 的 version_id 对 work.view 恒为空（原始事件仍保留具体版本）。
	seenVersion := ev.VersionID
	if ev.Type == EventWorkView {
		seenVersion = ""
	}
	tag, err := q.Exec(ctx, `
		insert into analytics_seen (visitor_key, work_id, event_type, version_id, bucket_key, bucket_date)
		values ($1, $2, $3, $4, $5, $6::date)
		on conflict do nothing`,
		dec.VisitorKey, ev.WorkID, ev.Type, seenVersion, dec.BucketKey, dec.BucketDate)
	if err != nil {
		return result, err
	}
	if tag.RowsAffected() == 0 {
		result.Reason = "去重窗口内已记录"
		return result, nil
	}

	eventID := ids.New("evt")
	var versionArg any
	if ev.VersionID != "" {
		versionArg = ev.VersionID
	}
	var actorArg any
	if ev.ActorID != "" {
		actorArg = ev.ActorID
	}
	if _, err := q.Exec(ctx, `
		insert into analytics_events (id, work_id, version_id, event_type, visitor_key, actor_id, source, occurred_at)
		values ($1, $2, $3, $4, $5, $6, $7, $8)`,
		eventID, ev.WorkID, versionArg, ev.Type, dec.VisitorKey, actorArg, ev.Source, dec.Now); err != nil {
		return result, err
	}

	switch ev.Type {
	case EventWorkView:
		if _, err := q.Exec(ctx, `update works set view_count = view_count + 1 where id = $1`, ev.WorkID); err != nil {
			return result, err
		}
	case EventVersionInstall:
		if _, err := q.Exec(ctx, `update works set install_count = install_count + 1 where id = $1`, ev.WorkID); err != nil {
			return result, err
		}
	}
	result.Recorded = true
	result.EventID = eventID
	return result, nil
}

// Record 在一个事务中记录事件（去重、原始事件与计数同事务，避免半更新）。
// 调用方必须忽略/记录返回的 error，不要因此让详情页失败。
func Record(ctx context.Context, store *db.Store, instanceSecret string, ev Event) (Result, error) {
	var result Result
	err := store.InTransaction(ctx, func(txCtx context.Context) error {
		var txErr error
		// InTransaction 会把 Store 的查询绑定到事务，因此这里继续传 store 即可。
		result, txErr = RecordTx(txCtx, store, instanceSecret, ev)
		return txErr
	})
	return result, err
}

// SafeRecord 记录事件并把失败降级为日志（统计失败不阻断主流程）。
func SafeRecord(ctx context.Context, store *db.Store, instanceSecret string, ev Event, logger *slog.Logger) Result {
	result, err := Record(ctx, store, instanceSecret, ev)
	if err != nil && logger != nil {
		logger.Warn("统计事件写入失败（已忽略，不影响主流程）",
			"error", err, "event", ev.Type, "workId", ev.WorkID, "versionId", ev.VersionID)
	}
	return result
}

// CleanupResult 是一次留存清理的结果（P1-12）。
type CleanupResult struct {
	EventsDeleted int64 // 删除的 analytics_events 行数
	SeenDeleted   int64 // 删除的 analytics_seen 行数
	Cutoff        time.Time
}

// Cleanup 清理超过 retention 的原始事件与去重行（默认由运维命令按 30 天调用）。
// 只删除 analytics_events / analytics_seen 两张统计表，不触碰作品与审计。
// 重复执行幂等；任一步失败返回错误并保留已提交部分由调用方决定是否重试。
func Cleanup(ctx context.Context, q db.Queryer, now time.Time, retention time.Duration) (CleanupResult, error) {
	if retention <= 0 {
		return CleanupResult{}, nil
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	cutoff := now.UTC().Add(-retention)
	res := CleanupResult{Cutoff: cutoff}
	tag, err := q.Exec(ctx, `delete from analytics_events where occurred_at < $1`, cutoff)
	if err != nil {
		return res, err
	}
	res.EventsDeleted = tag.RowsAffected()
	seenTag, err := q.Exec(ctx, `delete from analytics_seen where bucket_date < $1::date`, cutoff)
	if err != nil {
		return res, err
	}
	res.SeenDeleted = seenTag.RowsAffected()
	return res, nil
}

// RecordWorkView 记录作品浏览（EventWorkView）。
func RecordWorkView(ctx context.Context, store *db.Store, instanceSecret string, ev Event) (Result, error) {
	ev.Type = EventWorkView
	return Record(ctx, store, instanceSecret, ev)
}

// RecordVersionPreview 记录预览票据首次兑换（EventVersionPreview）。
func RecordVersionPreview(ctx context.Context, store *db.Store, instanceSecret string, ev Event) (Result, error) {
	ev.Type = EventVersionPreview
	return Record(ctx, store, instanceSecret, ev)
}

// RecordVersionInstall 记录确定性 tarball 下载完成（EventVersionInstall）。
func RecordVersionInstall(ctx context.Context, store *db.Store, instanceSecret string, ev Event) (Result, error) {
	ev.Type = EventVersionInstall
	return Record(ctx, store, instanceSecret, ev)
}

// RecordWorkFork 记录 Fork（EventWorkFork）。
func RecordWorkFork(ctx context.Context, store *db.Store, instanceSecret string, ev Event) (Result, error) {
	ev.Type = EventWorkFork
	return Record(ctx, store, instanceSecret, ev)
}
