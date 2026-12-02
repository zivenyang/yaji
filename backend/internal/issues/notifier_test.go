package issues

import (
	"context"
	"testing"

	"yaji/internal/notifications"
)

// TestEmitFailureDoesNotBlock 验证通知发送失败（store 为空）只记日志、不 panic、不向调用方传播。
// 主业务写成功后通知失败不得回滚或阻断响应。
func TestEmitFailureDoesNotBlock(t *testing.T) {
	s := &Service{}
	// 无 Store → notifications.Emit 返回错误；emit 必须吞掉错误（只记录日志）。
	s.emit(context.Background(), notifications.Event{
		UserID: "usr_emit_failure", Type: notifications.TypeIssueOpened,
	})
	// 空接收人直接跳过，不做任何写入。
	s.emit(context.Background(), notifications.Event{Type: notifications.TypeIssueOpened})
}
