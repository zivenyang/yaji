package issues

// 本文件实现 Issue 事件通知（docs/publish-model-p2-plan.md §2.3）。
//
// 关闭与修复回告在领域事务内登记，提交后投递。其他通知失败只记录日志。
// 自操作不通知自己；dedupe_key 由事件定位信息构造，唯一索引冲突时服务端忽略
// （即幂等重试不重复投递）。payload 只含白名单中的定位与公开信息，
// reporter/internalReason/私有来源/凭据不会进入通知。

import (
	"context"
	"log/slog"
	"strconv"

	"yaji/internal/notifications"
)

// emit 先把通知登记到事务性待投递表，再尽力立即投递；失败只记日志
// （不改变业务结果），后台 dispatcher 会按退避重试。
func (s *Service) emit(ctx context.Context, event notifications.Event) {
	if event.UserID == "" {
		return
	}
	if err := notifications.Enqueue(ctx, s.Store, event); err != nil {
		s.log().Error("登记 Issue 通知失败", "type", event.Type, "userId", event.UserID, "error", err)
	}
}

func (s *Service) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// issueNotifyTargets 返回 Issue 事件通知对象：作品所有者 + 指定额外对象，排除操作者。
func issueNotifyTargets(ownerID string, issue *Issue, excludeID string) []string {
	candidates := make([]string, 0, 2+len(issue.Assignees))
	if ownerID != "" {
		candidates = append(candidates, ownerID)
	}
	candidates = append(candidates, issue.AuthorID)
	for _, a := range issue.Assignees {
		candidates = append(candidates, a.ID)
	}
	return dedupeNotifyIDs(candidates, excludeID)
}

// issueActorTargets 返回 Issue 作者 + 指派人通知对象（关闭事件不通知作品所有者，除非其本人是作者/指派人）。
func issueActorTargets(issue *Issue, excludeID string) []string {
	candidates := []string{issue.AuthorID}
	for _, a := range issue.Assignees {
		candidates = append(candidates, a.ID)
	}
	return dedupeNotifyIDs(candidates, excludeID)
}

func dedupeNotifyIDs(ids []string, exclude string) []string {
	seen := make(map[string]bool, len(ids))
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id == "" || id == exclude || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func notifyStrPtr(v string) *string { return &v }

// issueNotifyPayload 构造白名单 payload：只含定位与公开信息。
func issueNotifyPayload(issue *Issue, actorDisplayName string) map[string]any {
	payload := map[string]any{
		"workId": issue.WorkID, "issueId": issue.ID, "issueNumber": issue.Number, "title": issue.Title,
	}
	if actorDisplayName != "" {
		payload["actorDisplayName"] = actorDisplayName
	}
	return payload
}

// notifyIssueOpened：issue_opened → 作品所有者（自建 Issue 不通知自己）。
func (s *Service) notifyIssueOpened(ctx context.Context, issue *Issue, workOwnerID, actorID, actorDisplayName string) {
	if workOwnerID == actorID {
		return
	}
	s.emit(ctx, notifications.Event{
		UserID: workOwnerID, Type: notifications.TypeIssueOpened,
		WorkID: notifyStrPtr(issue.WorkID), IssueID: notifyStrPtr(issue.ID), ActorID: notifyStrPtr(actorID),
		Payload:   issueNotifyPayload(issue, actorDisplayName),
		DedupeKey: "issue_opened:" + issue.ID,
	})
}

// notifyIssueCommented：issue_commented → 所有者 + Issue 作者 + 指派人，排除操作者。
func (s *Service) notifyIssueCommented(ctx context.Context, issue *Issue, commentID, workOwnerID, actorID, actorDisplayName string) {
	if workOwnerID == "" {
		return
	}
	payload := issueNotifyPayload(issue, actorDisplayName)
	payload["commentId"] = commentID
	for _, target := range issueNotifyTargets(workOwnerID, issue, actorID) {
		s.emit(ctx, notifications.Event{
			UserID: target, Type: notifications.TypeIssueCommented,
			WorkID: notifyStrPtr(issue.WorkID), IssueID: notifyStrPtr(issue.ID), ActorID: notifyStrPtr(actorID),
			Payload:   payload,
			DedupeKey: "issue_commented:" + commentID + ":" + target,
		})
	}
}

// issueClosedEvents 构造 issue.closed 通知事件：作者与指派人（排除操作者），
// 去重与回告都绑定到本次关闭的修订号。
func issueClosedEvents(issue *Issue, actorID, actorDisplayName string) []notifications.Event {
	payload := issueNotifyPayload(issue, actorDisplayName)
	if issue.StateReason != nil {
		payload["stateReason"] = *issue.StateReason
	}
	if issue.FixedVersionID != nil {
		payload["versionId"] = *issue.FixedVersionID
	}
	events := make([]notifications.Event, 0, 2)
	for _, target := range issueActorTargets(issue, actorID) {
		events = append(events, notifications.Event{
			UserID: target, Type: notifications.TypeIssueClosed,
			WorkID: notifyStrPtr(issue.WorkID), IssueID: notifyStrPtr(issue.ID), ActorID: notifyStrPtr(actorID),
			Payload:            payload,
			DedupeKey:          "issue_closed:" + issue.ID + ":r" + strconv.FormatInt(issue.ResolutionRevision, 10),
			ResolutionRevision: &issue.ResolutionRevision,
		})
	}
	return events
}

type resolutionNotice struct {
	issueID, actorID, actorDisplayName string
	late                               bool
}

// ApplyPatch waits for all fields on one issue, including assignees and
// visibility, before computing the audience. The copy belongs to this patch
// alone. Independent commands still enqueue inside their own transaction.
func (s *Service) ApplyPatch(ctx context.Context, apply func(context.Context, *Service) error) error {
	return s.Store.InTransaction(ctx, func(txCtx context.Context) error {
		var notice resolutionNotice
		patch := *s
		patch.patch = &notice
		if err := apply(txCtx, &patch); err != nil || notice.issueID == "" {
			return err
		}
		issue, err := s.loadIssueFull(txCtx, notice.issueID, notice.actorID)
		if err != nil || issue.Deleted() {
			return err
		}
		return s.notifyResolution(txCtx, issue, notice.actorID, notice.actorDisplayName, notice.late)
	})
}

func (s *Service) notifyResolution(ctx context.Context, issue *Issue, actorID, actorDisplayName string, late bool) error {
	if s.patch != nil {
		*s.patch = resolutionNotice{issue.ID, actorID, actorDisplayName, late}
		return nil
	}
	if !late {
		for _, event := range issueClosedEvents(issue, actorID, actorDisplayName) {
			if err := notifications.Enqueue(ctx, s.Store, event); err != nil {
				return err
			}
		}
	}
	if issue.FixedVersionID != nil {
		return notifications.EnqueueFix(ctx, s.Store, issue.ID, actorID, late)
	}
	return nil
}

// notifyIssueAssigned：issue_assigned → 新被指派人，排除操作者。
func (s *Service) notifyIssueAssigned(ctx context.Context, issue *Issue, newAssigneeIDs []string, actorID, actorDisplayName string) {
	for _, target := range dedupeNotifyIDs(newAssigneeIDs, actorID) {
		s.emit(ctx, notifications.Event{
			UserID: target, Type: notifications.TypeIssueAssigned,
			WorkID: notifyStrPtr(issue.WorkID), IssueID: notifyStrPtr(issue.ID), ActorID: notifyStrPtr(actorID),
			Payload:   issueNotifyPayload(issue, actorDisplayName),
			DedupeKey: "issue_assigned:" + issue.ID + ":" + target,
		})
	}
}
