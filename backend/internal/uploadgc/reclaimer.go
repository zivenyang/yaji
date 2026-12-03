// Package uploadgc 统一上传暂存对象（upload_orphan_objects）的回收生命周期。
//
// 设计（ROOT-CAUSE-AND-FIX-PLAN.md §2.2 / §2.10，GA-CLOSEOUT-PLAN AR-3）：
//   - 写入方在短事务里登记「暂存对象责任」；提交引用时只在台账行仍存在且未被
//     认领时删除该行（见 ReleaseRegistration）。若回收已认领，登记必须失败，
//     迟到写入不得变成可消费引用，并重建责任交有界复扫删除（ReestablishLateObject）。
//   - 回收方先在短事务里持久认领（claimed_at/claim_token + FOR UPDATE SKIP LOCKED），
//     在同一事务复核无 slot/part/uploads.storage_key 引用、无活跃完成代次；认领提交
//     后对象 I/O 在事务外进行，绝不持上传/作品行锁。
//   - 删除成功按 (key, claim_token) CAS 销账；删除失败或结果不明保留责任并退避，
//     租约过期的认领可被下一次复扫接管。key 每尝试唯一、永不复用。
//   - API 后台复扫、yaji-admin cleanup-uploads 与 stats 保留清理共用本包；dry-run
//     只做只读计数，零写。
package uploadgc

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"

	"yaji/internal/db"
	"yaji/internal/ids"
	"yaji/internal/storage"
)

const (
	// DefaultClaimLease 是持久认领的租约：超过租约仍未销账的认领视为进程崩溃遗留，
	// 后续复扫可以接管，避免删除责任随进程退出永久丢失。
	DefaultClaimLease = 5 * time.Minute
	// DefaultBackoffBase 是删除失败后的初始退避；按 attempts 指数增长并有上限。
	DefaultBackoffBase = 60 * time.Second
	// DefaultDeleteTimeout 是单对象删除 I/O 的有界超时。对象 I/O 在事务外进行，
	// 但挂起的 S3 调用不能永久持有持久认领：超时按「结果不明」处理，保留责任并退避，
	// 故障恢复后同一复扫可继续推进（不需要等认领租约 5 分钟）。
	DefaultDeleteTimeout = 30 * time.Second
	// bookkeepingTimeout 是销账/退避记录等短事务的独立超时；调用方 ctx 被取消时
	// 仍要落下责任，不能因为客户端断开而丢失删除责任。
	bookkeepingTimeout = 5 * time.Second
	// maxBackoff 是单次退避上限（15 分钟），避免故障恢复后责任被拖太久。
	maxBackoff = 15 * time.Minute
	// maxLastErrorLen 限制台账 last_error 长度，避免异常文本无限增长。
	maxLastErrorLen = 500
)

// ErrReclaimed 表示该对象的回收已持久认领：迟到的写入登记不得提交引用。
var ErrReclaimed = errors.New("uploadgc: upload object reclaim already claimed")

// Options 控制一次有界复扫。
type Options struct {
	// Limit 是本次最多处理的责任行数（<=0 时使用 20）。
	Limit int
	// DryRun=true 只统计候选，不做任何写操作（不认领、不删除对象、不销账）。
	DryRun bool
	// Now 是本次运行时间（零值=当前 UTC），测试可注入固定时间。
	Now time.Time
	// ClaimLease 覆盖默认认领租约（0=DefaultClaimLease）。
	ClaimLease time.Duration
	// BackoffBase 覆盖默认失败退避基数（0=DefaultBackoffBase）。
	BackoffBase time.Duration
	// DeleteTimeout 覆盖单对象删除 I/O 超时（0=DefaultDeleteTimeout）；测试可注入
	// 1–2s 断言「结果不明」路径有界保留责任。
	DeleteTimeout time.Duration
}

func (o Options) normalized() Options {
	if o.Limit <= 0 {
		o.Limit = 20
	}
	if o.ClaimLease <= 0 {
		o.ClaimLease = DefaultClaimLease
	}
	if o.BackoffBase <= 0 {
		o.BackoffBase = DefaultBackoffBase
	}
	if o.DeleteTimeout <= 0 {
		o.DeleteTimeout = DefaultDeleteTimeout
	}
	if o.Now.IsZero() {
		o.Now = time.Now().UTC()
	} else {
		o.Now = o.Now.UTC()
	}
	return o
}

// Result 是一次复扫的聚合结果（便于命令/指标输出，不含对象 key）。
type Result struct {
	DryRun     bool  `json:"dryRun"`
	Candidates int64 `json:"candidates"`
	Claimed    int64 `json:"claimed"`
	Deleted    int64 `json:"deleted"`
	Failed     int64 `json:"failed"`
	Skipped    int64 `json:"skipped"`
	Remaining  int64 `json:"remaining"`
}

// Reclaimer 是上传暂存对象回收器。Blob 仅在非 dry-run 时需要。
type Reclaimer struct {
	Store  *db.Store
	Blob   storage.Store
	Logger *slog.Logger
}

func (r *Reclaimer) log() *slog.Logger {
	if r != nil && r.Logger != nil {
		return r.Logger
	}
	return slog.Default()
}

// eligiblePredicate 是「当前可认领」的统一谓词 $1=now、$2=staleBefore。
// 回收与 dry-run 计数使用同一谓词，保证预演和实际执行口径一致。
const eligiblePredicate = `o.next_attempt_at <= $1
  and (o.claimed_at is null or o.claimed_at < $2)
  and not exists (select 1 from upload_slots s where s.storage_key = o.key)
  and not exists (select 1 from upload_parts p where p.storage_key = o.key)
  and not exists (select 1 from uploads u where u.storage_key = o.key)
  and not exists (select 1 from uploads u
                  where u.id = o.upload_id and u.completion_id is not null
                    and u.completion_expires_at is not null and u.completion_expires_at > $1)`

// referencePredicate 是认领事务内的引用复核（$1=key、$2=uploadID、$3=now）。
// 同时覆盖槽位、旧分片、主对象引用与活跃完成代次：任一存在都不得删除对象。
const referencePredicate = `select exists (select 1 from upload_slots where storage_key = $1)
    or exists (select 1 from upload_parts where storage_key = $1)
    or exists (select 1 from uploads where storage_key = $1)
    or exists (select 1 from uploads
               where id = $2 and completion_id is not null
                 and completion_expires_at is not null and completion_expires_at > $3)`

type candidate struct {
	Key      string `db:"key"`
	UploadID string `db:"upload_id"`
	Attempts int    `db:"attempts"`
}

// Run 执行一次有界复扫。单个对象失败不会中断批次；剩余量在 Result.Remaining 给出，
// 调用方可按需重复执行分批推进。
func (r *Reclaimer) Run(ctx context.Context, opts Options) (Result, error) {
	if r == nil || r.Store == nil {
		return Result{}, errors.New("uploadgc: nil store")
	}
	opts = opts.normalized()
	now := opts.Now
	staleBefore := now.Add(-opts.ClaimLease)
	res := Result{DryRun: opts.DryRun}

	// dry-run 与 execute 共用同一可认领谓词；dry-run 不写库、不访问对象存储。
	if opts.DryRun {
		if err := r.Store.QueryRow(ctx,
			`select count(*) from upload_orphan_objects o where `+eligiblePredicate,
			now, staleBefore).Scan(&res.Candidates); err != nil {
			return res, fmt.Errorf("uploadgc: 统计可认领对象失败: %w", err)
		}
		res.Remaining = res.Candidates
		return res, nil
	}
	if r.Blob == nil {
		return res, errors.New("uploadgc: 非 dry-run 需要对象存储")
	}
	rows, err := db.All[candidate](ctx, r.Store,
		`select o.key, o.upload_id, o.attempts from upload_orphan_objects o
		 where `+eligiblePredicate+`
		 order by o.next_attempt_at, o.key limit $3`, now, staleBefore, opts.Limit)
	if err != nil {
		return res, fmt.Errorf("uploadgc: 扫描可认领对象失败: %w", err)
	}
	for _, row := range rows {
		res.Candidates++
		token, claimed, cerr := r.claim(ctx, row.Key, opts, now, staleBefore)
		if cerr != nil {
			res.Failed++
			r.log().Warn("认领上传暂存对象失败，保留责任等待复扫", "error", cerr)
			continue
		}
		if !claimed {
			// 引用出现、已被其它回收器认领或行已消失：交给对应事务收尾。
			res.Skipped++
			continue
		}
		res.Claimed++
		delErr := r.deleteObject(ctx, row.Key, opts.DeleteTimeout)
		if delErr != nil && !errors.Is(delErr, storage.ErrNotFound) {
			// 删除明确失败或结果不明（超时等）：不销账，保留责任并退避。
			res.Failed++
			r.markFailed(ctx, row.Key, token, row.Attempts, opts, now, delErr)
			continue
		}
		res.Deleted++
		if serr := r.settle(ctx, row.Key, token); serr != nil {
			// 对象已删除；销账失败只影响责任行回收时延，租约过期后可被接管。
			res.Failed++
			r.log().Warn("删除上传暂存对象后销账失败，保留责任等待接管", "error", serr)
		}
	}
	if err := r.Store.QueryRow(ctx,
		`select count(*) from upload_orphan_objects o where `+eligiblePredicate,
		now, staleBefore).Scan(&res.Remaining); err != nil {
		r.log().Warn("统计上传暂存对象剩余量失败", "error", err)
	}
	if res.Failed > 0 {
		return res, fmt.Errorf("uploadgc: %d 个上传暂存对象删除/销账失败（已保留可重试责任）", res.Failed)
	}
	return res, nil
}

// claim 在短事务内持久认领一行：FOR UPDATE SKIP LOCKED 后复核到期、租约与引用，
// 再条件更新 claimed_at/claim_token。返回的 token 用于后续 CAS 销账。
func (r *Reclaimer) claim(ctx context.Context, key string, opts Options, now, staleBefore time.Time) (string, bool, error) {
	token := ids.New("uclaim")
	claimed := false
	err := r.Store.InTransaction(ctx, func(txCtx context.Context) error {
		var (
			uploadID  string
			attempts  int
			claimedAt *time.Time
			nextAt    time.Time
		)
		err := r.Store.QueryRow(txCtx,
			`select upload_id, attempts, claimed_at, next_attempt_at
			   from upload_orphan_objects where key = $1 for update skip locked`, key).
			Scan(&uploadID, &attempts, &claimedAt, &nextAt)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // 行已消失或被其它事务锁定：跳过
		}
		if err != nil {
			return err
		}
		if nextAt.After(now) {
			return nil
		}
		if claimedAt != nil && !claimedAt.Before(staleBefore) {
			return nil // 有效认领仍被其它回收器持有
		}
		var referenced bool
		if err := r.Store.QueryRow(txCtx, referencePredicate, key, uploadID, now).Scan(&referenced); err != nil {
			return err
		}
		if referenced {
			// 引用已出现：登记/完成事务会在自己的事务内删除台账行；不需要回收。
			return nil
		}
		tag, err := r.Store.Exec(txCtx,
			`update upload_orphan_objects set claimed_at = $2, claim_token = $3
			   where key = $1 and attempts = $4
			     and (claimed_at is null or claimed_at < $5)`,
			key, now, token, attempts, staleBefore)
		if err != nil {
			return err
		}
		claimed = tag.RowsAffected() == 1
		return nil
	})
	return token, claimed, err
}

// deleteObject 在事务外执行单对象删除，并施加有界超时。超时/取消按删除失败（结果不明）
// 处理：保留责任、退避，绝不在对象 I/O 未确认时销账。
func (r *Reclaimer) deleteObject(ctx context.Context, key string, timeout time.Duration) error {
	ioCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return r.Blob.Delete(ioCtx, key)
}

// bookkeepingContext 返回独立于调用方取消的短超时 ctx（保留事务绑定等 values）。
func bookkeepingContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), bookkeepingTimeout)
}

// settle 在对象删除成功后按认领令牌 CAS 销账；令牌不匹配说明迟到写入方已接管责任行，
// 该行会由有界复扫继续处理，不能误删。
func (r *Reclaimer) settle(ctx context.Context, key, token string) error {
	uctx, cancel := bookkeepingContext(ctx)
	defer cancel()
	_, err := r.Store.Exec(uctx,
		`delete from upload_orphan_objects where key = $1 and claim_token = $2`, key, token)
	return err
}

// markFailed 保留删除责任：attempts+1、按指数退避推迟、清除认领。任何错误（包括
// 结果不明）都走同一路径，绝不在未确认删除时销账。
func (r *Reclaimer) markFailed(ctx context.Context, key, token string, attempts int, opts Options, now time.Time, cause error) {
	backoff := opts.BackoffBase
	for i := 0; i < attempts && i < 6; i++ {
		backoff *= 2
	}
	if backoff > maxBackoff {
		backoff = maxBackoff
	}
	msg := truncateError(cause)
	uctx, cancel := bookkeepingContext(ctx)
	defer cancel()
	if _, err := r.Store.Exec(uctx,
		`update upload_orphan_objects
		    set attempts = attempts + 1, next_attempt_at = $2, last_error = $3,
		        claimed_at = null, claim_token = null
		  where key = $1 and claim_token = $4`,
		key, now.Add(backoff), msg, token); err != nil {
		r.log().Warn("记录上传暂存对象删除失败责任失败", "error", err)
	}
}

func truncateError(err error) string {
	if err == nil {
		return ""
	}
	msg := err.Error()
	if len(msg) > maxLastErrorLen {
		msg = msg[:maxLastErrorLen]
	}
	return msg
}

// DeleteObjectNow 立即尝试删除单个暂存对象（替换引用/迟到对象清理路径）：
// 先登记或复用责任行，再走同一认领/删除/失败退避规则。对象已不存在视为成功。
// 删除失败时责任行保留，返回错误仅供调用方告警，不得据此向用户报告删除成功。
func (r *Reclaimer) DeleteObjectNow(ctx context.Context, uploadID, key string) error {
	if r == nil || r.Store == nil {
		return errors.New("uploadgc: nil store")
	}
	if key == "" {
		return nil
	}
	if _, err := r.Store.Exec(ctx,
		`insert into upload_orphan_objects(key, upload_id, created_at, next_attempt_at)
		 values ($1, $2, now(), now())
		 on conflict (key) do update set next_attempt_at = least(upload_orphan_objects.next_attempt_at, now())`,
		key, uploadID); err != nil {
		return fmt.Errorf("uploadgc: 登记待删除暂存对象失败: %w", err)
	}
	if r.Blob == nil {
		return errors.New("uploadgc: nil blob")
	}
	now := time.Now().UTC()
	opts := Options{ClaimLease: DefaultClaimLease, BackoffBase: DefaultBackoffBase,
		DeleteTimeout: DefaultDeleteTimeout}.normalized()
	token, claimed, err := r.claim(ctx, key, opts, now, now.Add(-DefaultClaimLease))
	if err != nil {
		return fmt.Errorf("uploadgc: 认领待删除暂存对象失败: %w", err)
	}
	if !claimed {
		// 已被其它删除者持有（或重新出现引用）：由持有者/复扫收尾。
		return nil
	}
	delErr := r.deleteObject(ctx, key, opts.DeleteTimeout)
	if delErr != nil && !errors.Is(delErr, storage.ErrNotFound) {
		r.markFailed(ctx, key, token, 0, opts, now, delErr)
		return fmt.Errorf("uploadgc: 删除暂存对象失败（责任已保留，等待复扫）: %w", delErr)
	}
	return r.settle(ctx, key, token)
}

// ReleaseRegistration 在「提交槽位/主对象引用」的同一事务内删除责任台账行。
// 仅当该行仍存在且未被任何回收器持久认领时成功（RowsAffected=1）；否则返回
// ErrReclaimed，调用方必须回滚本次登记（不得提交引用）。
func ReleaseRegistration(ctx context.Context, store *db.Store, key string) error {
	if store == nil {
		return errors.New("uploadgc: nil store")
	}
	tag, err := store.Exec(ctx,
		`delete from upload_orphan_objects where key = $1 and claimed_at is null`, key)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return ErrReclaimed
	}
	return nil
}

// ReestablishLateObject 在登记因 ErrReclaimed 失败后重建/恢复迟到对象的删除责任：
//   - 台账行已被回收器删除：插入新的未认领、立即到期的责任行；
//   - 台账行已被认领：清除认领，旧认领者的 CAS 销账会失败，责任行留给有界复扫；
//   - 与旧认领者/新复扫的任意交错都保证最终存在一行未被认领的责任。
//
// key 每尝试唯一且只由本次写入产生，因此这里不会覆盖其它写入方的在途对象责任。
func ReestablishLateObject(ctx context.Context, store *db.Store, uploadID, key string) error {
	if store == nil {
		return errors.New("uploadgc: nil store")
	}
	if key == "" {
		return nil
	}
	_, err := store.Exec(ctx,
		`insert into upload_orphan_objects(key, upload_id, created_at, next_attempt_at, last_error)
		 values ($1, $2, now(), now(), 'late_write_reclaimed')
		 on conflict (key) do update
		    set claimed_at = null, claim_token = null, next_attempt_at = now(),
		        last_error = 'late_write_reclaimed'`,
		key, uploadID)
	return err
}
