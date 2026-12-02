package stats

import (
	"testing"
	"time"
)

func TestUTCDayAndDayString(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	in := time.Date(2026, 12, 2, 7, 30, 0, 0, loc) // UTC 2026-12-01 23:30
	if got := dayString(in); got != "2026-12-01" {
		t.Fatalf("dayString 应按 UTC 自然日，got %q", got)
	}
	d := utcDay(in)
	if d.Hour() != 0 || d.Location() != time.UTC {
		t.Fatalf("utcDay 应返回 UTC 零时，got %v", d)
	}
}

func TestOptionsNormalized(t *testing.T) {
	got := Options{}.normalized()
	if got.LookbackDays != DefaultLookbackDays || got.EventRetentionDays != DefaultEventRetentionDays ||
		got.AggregateRetentionMonths != DefaultAggregateRetentionMonth {
		t.Fatalf("默认值未生效: %+v", got)
	}
	custom := Options{LookbackDays: 3, EventRetentionDays: 7, AggregateRetentionMonths: 12}.normalized()
	if custom.LookbackDays != 3 || custom.EventRetentionDays != 7 || custom.AggregateRetentionMonths != 12 {
		t.Fatalf("显式值被覆盖: %+v", custom)
	}
}

func TestWorkerConfigNormalized(t *testing.T) {
	got := WorkerConfig{}.normalized()
	if got.Interval != 5*time.Minute || got.CleanupInterval != 24*time.Hour {
		t.Fatalf("worker 默认周期错误: %+v", got)
	}
}
