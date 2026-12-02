package stats

import (
	"testing"
	"time"
)

func TestValidateRetentionOptions(t *testing.T) {
	base := RetentionOptions{NotificationRetentionDays: 180, TicketGrace: time.Hour, UploadGrace: time.Hour, Limit: 200}
	if err := ValidateRetentionOptions(base); err != nil {
		t.Fatalf("合法保留策略被拒绝: %v", err)
	}
	cases := []struct {
		name string
		mut  func(*RetentionOptions)
	}{
		{"负通知保留期", func(o *RetentionOptions) { o.NotificationRetentionDays = -1 }},
		{"负审计保留期", func(o *RetentionOptions) { o.AuditRetentionDays = -1 }},
		{"审计低于 365 天", func(o *RetentionOptions) { o.AuditRetentionDays = 364 }},
		{"负票据宽限", func(o *RetentionOptions) { o.TicketGrace = -time.Second }},
		{"负上传宽限", func(o *RetentionOptions) { o.UploadGrace = -time.Second }},
		{"limit 为负", func(o *RetentionOptions) { o.Limit = -1 }},
		{"limit 超上限", func(o *RetentionOptions) { o.Limit = 1001 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := base
			tc.mut(&opts)
			if err := ValidateRetentionOptions(opts); err == nil {
				t.Fatalf("非法策略应被拒绝: %+v", opts)
			}
		})
	}
	// 审计默认 0=不清理；365 天显式启用合法。
	if err := ValidateRetentionOptions(RetentionOptions{AuditRetentionDays: 0, TicketGrace: time.Hour, UploadGrace: time.Hour, Limit: 1}); err != nil {
		t.Fatalf("审计关闭应合法: %v", err)
	}
	if err := ValidateRetentionOptions(RetentionOptions{AuditRetentionDays: 365, TicketGrace: time.Hour, UploadGrace: time.Hour, Limit: 1}); err != nil {
		t.Fatalf("审计 365 天应合法: %v", err)
	}
}

func TestRetentionOptionsNormalizedDefaults(t *testing.T) {
	opts := RetentionOptions{}.normalized()
	if opts.Limit != 200 {
		t.Fatalf("limit 默认=%d，期望 200", opts.Limit)
	}
	if opts.TicketGrace != 24*time.Hour || opts.UploadGrace != 24*time.Hour {
		t.Fatalf("宽限期默认异常: ticket=%s upload=%s", opts.TicketGrace, opts.UploadGrace)
	}
	if opts.Now.Location() != time.UTC {
		t.Fatalf("Now 应归一为 UTC")
	}
}
