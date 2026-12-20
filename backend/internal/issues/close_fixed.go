package issues

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// 本文件实现「关闭 completed + 关联 fixedVersionId」的原子动作与只读预校验。
//
// 背景：PATCH Issue 可能同时携带 state=closed/completed 与 fixedVersionId。
// fixedVersion 属于产品校验（同作品、已发布、未撤回、晚于上下文版本），校验失败时
// 必须让整个关闭动作不生效；因此：
//   - CheckFixedVersion 在 handler 执行任何写操作前做只读预校验；
//   - CloseWithFixedVersion 在单个事务内完成状态迁移 + fixed_version_id 写入，
//     校验失败（404 version_not_found / 409 invalid_state）时不写任何行。

// CheckFixedVersion 只读校验 fixedVersionId 的产品规则，不写库。
//
// closingCompleted=true 表示本次请求同时会把 Issue 关闭为 completed（迁移前状态
// 还可能是 open），此时只校验版本事实；否则要求 Issue 当前已是 closed/completed。
func (s *Service) CheckFixedVersion(ctx context.Context, issueID, versionID string, closingCompleted bool) error {
	versionID = strings.TrimSpace(versionID)
	if versionID == "" {
		return nil
	}
	issue, err := s.loadIssue(ctx, issueID, false, "")
	if err != nil {
		return err
	}
	if issue.DeletedAt != nil {
		return ErrIssueNotFound()
	}
	work, err := s.loadWorkTx(ctx, issue.WorkID, false)
	if err != nil {
		return err
	}
	if !closingCompleted && !fixedVersionRequiresCompleted(issue) {
		return ErrInvalidState("只有关闭原因为 completed 的 Issue 才能关联修复版本")
	}
	candidate, err := versionInWork(ctx, s.Store, work.ID, versionID)
	if err != nil {
		return err
	}
	contextVersion, err := s.contextVersion(ctx, issue)
	if err != nil {
		return err
	}
	return ValidateFixedVersion(work.ID, candidate, contextVersion)
}

func fixedVersionRequiresCompleted(issue *Issue) bool {
	return issue.State == StateClosed && issue.StateReason != nil && *issue.StateReason == ReasonCompleted
}

// contextVersion 读取 Issue 的上下文版本事实（用于 fixedVersion 发布时间比较）。
func (s *Service) contextVersion(ctx context.Context, issue *Issue) (*VersionRef, error) {
	if issue.VersionContextID == nil || strings.TrimSpace(*issue.VersionContextID) == "" {
		return nil, nil
	}
	return versionInWork(ctx, s.Store, issue.WorkID, *issue.VersionContextID)
}

// CloseWithFixedVersionInput 是「关闭 completed + 关联修复版本」原子动作入参。
type CloseWithFixedVersionInput struct {
	IssueID          string
	ActorID          string
	ActorDisplayName string
	IsOwner          bool
	Reason           string
	FixedVersionID   string
	Now              time.Time
}

// CloseWithFixedVersion 在单个事务内关闭 Issue 为 completed 并写入 fixed_version_id。
//
// 事务顺序：锁 Issue 行 → 身份/生命周期/状态机校验 → fixedVersion 产品校验 →
// 一次 update（state/reason/fixed_version_id/closed_by/closed_at）→ closed 事件。
// 任一校验失败（含 version_not_found/invalid_state）都不写状态，Issue 保持 open。
func (s *Service) CloseWithFixedVersion(ctx context.Context, in CloseWithFixedVersionInput) (*Issue, error) {
	reason := strings.TrimSpace(in.Reason)
	if reason != ReasonCompleted {
		return nil, ErrInvalidState("只有关闭原因为 completed 的 Issue 才能关联修复版本")
	}
	fixedVersionID := strings.TrimSpace(in.FixedVersionID)
	if fixedVersionID == "" {
		return nil, ErrInvalidState("fixedVersionId 不能为空")
	}
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		issue, err := s.loadIssue(txCtx, in.IssueID, true, in.ActorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		if !CanChangeState(issue.AuthorID, in.ActorID, in.IsOwner) {
			return ErrForbidden("只有 Issue 提交者或作品所有者可以关闭 Issue")
		}
		work, err := s.loadWorkTx(txCtx, issue.WorkID, false)
		if err != nil {
			return err
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		// 状态机校验（已关闭 → 409 invalid_state）在任何写入之前。
		if _, _, err := Transition(issue.State, StateClosed, &reason); err != nil {
			return err
		}
		candidate, err := versionInWork(txCtx, s.Store, work.ID, fixedVersionID)
		if err != nil {
			return err
		}
		contextVersion, err := s.contextVersion(txCtx, issue)
		if err != nil {
			return err
		}
		if err := ValidateFixedVersion(work.ID, candidate, contextVersion); err != nil {
			return err
		}
		if _, err := s.Store.Exec(txCtx, `update issues set state='closed', state_reason=$2,
				fixed_version_id=$3, closed_by=$4, closed_at=$5, updated_at=$5, resolution_revision=resolution_revision+1 where id=$1`,
			issue.ID, reason, candidate.ID, in.ActorID, in.Now); err != nil {
			return fmt.Errorf("关闭 Issue 并关联修复版本失败: %w", err)
		}
		if err := appendEvent(txCtx, s.Store, issue.ID, in.ActorID, EventClosed, map[string]any{
			"stateReason": reason, "fixedVersionId": candidate.ID,
		}, in.Now); err != nil {
			return err
		}
		loaded, err := s.loadIssueFull(txCtx, issue.ID, in.ActorID)
		if err != nil {
			return err
		}
		out = loaded
		// 通知与业务终态同事务登记；投递失败由后台 dispatcher 重试。
		if err := s.notifyResolution(txCtx, loaded, in.ActorID, in.ActorDisplayName, false); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 投递由调用方的提交后钩子/后台 dispatcher 完成；这里不再事务内派发，
	// 避免通知依赖故障把外层（幂等/HTTP）事务拖入 aborted 状态。
	return out, nil
}

// ResolveIssueInput 是 MCP/HTTP 共用的“标记已修复并关闭”命令入参。
// 只接受 fixedVersionId + completed，其他管理字段不得混入本命令。
type ResolveIssueInput struct {
	// WorkID 是问题所在作品；用于先锁作品再锁 Issue，和版本治理保持顺序。
	WorkID           string
	IssueID          string
	ActorID          string
	ActorDisplayName string
	FixedVersionID   string
	Reason           string
	Now              time.Time
}

// ResolveIssue 在单个事务内完成“关闭 completed + 关联修复版本”。
//
// 与通用 PATCH 不同，本命令在事务内重新读取作品所有者与 Issue 当前状态，
// 不接受调用方在事务外计算的 IsOwner；锁定顺序为作品 → Issue → 修复版本事实，
// 与版本治理/撤回的写路径保持等价串行化。通知在提交后发送，失败可重试。
func (s *Service) ResolveIssue(ctx context.Context, in ResolveIssueInput) (*Issue, error) {
	reason := strings.TrimSpace(in.Reason)
	if reason == "" {
		reason = ReasonCompleted
	}
	if reason != ReasonCompleted {
		return nil, ErrInvalidState("resolve 只接受 closed/completed")
	}
	fixedVersionID := strings.TrimSpace(in.FixedVersionID)
	if fixedVersionID == "" {
		return nil, ErrInvalidState("fixedVersionId 不能为空")
	}
	var out *Issue
	err := s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		// 先锁作品，再锁 Issue：任何凭事务外 IsOwner 放行的调用都在这里被复核。
		work, err := s.loadWorkTx(txCtx, in.WorkID, true)
		if err != nil {
			return err
		}
		if work.OwnerID != in.ActorID {
			return ErrForbidden("只有作品所有者可以执行 resolve（需要 yaji:publish）")
		}
		if err := checkWritable(work, false); err != nil {
			return err
		}
		issue, err := s.loadIssue(txCtx, in.IssueID, true, in.ActorID)
		if err != nil {
			return err
		}
		if issue.DeletedAt != nil {
			return ErrIssueNotFound()
		}
		if issue.WorkID != in.WorkID {
			return ErrInvalidState("Issue 不属于指定作品")
		}
		// 状态机校验在任何写入之前：已关闭 → invalid_state。
		if _, _, err := Transition(issue.State, StateClosed, &reason); err != nil {
			return err
		}
		candidate, err := versionInWork(txCtx, s.Store, work.ID, fixedVersionID)
		if err != nil {
			return err
		}
		contextVersion, err := s.contextVersion(txCtx, issue)
		if err != nil {
			return err
		}
		if err := ValidateFixedVersion(work.ID, candidate, contextVersion); err != nil {
			return err
		}
		if _, err := s.Store.Exec(txCtx, `update issues set state='closed', state_reason=$2,
				fixed_version_id=$3, closed_by=$4, closed_at=$5, updated_at=$5, resolution_revision=resolution_revision+1 where id=$1`,
			issue.ID, reason, candidate.ID, in.ActorID, in.Now); err != nil {
			return fmt.Errorf("关闭 Issue 并关联修复版本失败: %w", err)
		}
		if err := appendEvent(txCtx, s.Store, issue.ID, in.ActorID, EventClosed, map[string]any{
			"stateReason": reason, "fixedVersionId": candidate.ID, "command": "resolve",
		}, in.Now); err != nil {
			return err
		}
		loaded, err := s.loadIssueFull(txCtx, issue.ID, in.ActorID)
		if err != nil {
			return err
		}
		out = loaded
		// 通知与业务终态同事务登记；投递失败由后台 dispatcher 重试。
		if err := s.notifyResolution(txCtx, loaded, in.ActorID, in.ActorDisplayName, false); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	// 投递由调用方的提交后钩子/后台 dispatcher 完成；这里不再事务内派发，
	// 避免通知依赖故障把外层（幂等/HTTP）事务拖入 aborted 状态。
	return out, nil
}
