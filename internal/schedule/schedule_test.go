package schedule

import (
	"testing"
	"time"
)

var cst = time.FixedZone("CST", 8*3600)

func TestNext(t *testing.T) {
	tests := []struct {
		name   string
		spec   Spec
		after  time.Time
		want   time.Time
		wantOK bool
	}{
		{"daily 已过当天时间", Spec{Kind: KindDaily, At: "02:30"},
			time.Date(2026, 12, 8, 3, 0, 0, 0, cst), time.Date(2026, 12, 9, 2, 30, 0, 0, cst), true},
		{"daily 当天未到", Spec{Kind: KindDaily, At: "02:30"},
			time.Date(2026, 12, 8, 1, 0, 0, 0, cst), time.Date(2026, 12, 8, 2, 30, 0, 0, cst), true},
		{"daily UTC", Spec{Kind: KindDaily, At: "02:30"},
			time.Date(2026, 12, 8, 3, 0, 0, 0, time.UTC), time.Date(2026, 12, 9, 2, 30, 0, 0, time.UTC), true},
		// 2026-12-08 是周二；下个周日是 12-13
		{"weekly 周日 04:00", Spec{Kind: KindWeekly, At: "04:00", Weekday: 0},
			time.Date(2026, 12, 8, 3, 0, 0, 0, cst), time.Date(2026, 12, 13, 4, 0, 0, 0, cst), true},
		{"interval 6 小时", Spec{Kind: KindInterval, Hours: 6},
			time.Date(2026, 12, 8, 3, 0, 0, 0, cst), time.Date(2026, 12, 8, 9, 0, 0, 0, cst), true},
		{"cron 每 2 小时", Spec{Kind: KindCron, Cron: "0 */2 * * *"},
			time.Date(2026, 12, 8, 3, 0, 0, 0, cst), time.Date(2026, 12, 8, 4, 0, 0, 0, cst), true},
		{"manual", Spec{Kind: KindManual},
			time.Date(2026, 12, 8, 3, 0, 0, 0, cst), time.Time{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.spec.Next(tt.after)
			if ok != tt.wantOK {
				t.Fatalf("ok = %v, want %v", ok, tt.wantOK)
			}
			if !got.Equal(tt.want) {
				t.Fatalf("Next = %v, want %v", got, tt.want)
			}
			if ok && got.Location().String() != tt.after.Location().String() {
				t.Fatalf("时区 = %v, want %v", got.Location(), tt.after.Location())
			}
		})
	}
}

func TestValidate(t *testing.T) {
	ok := []Spec{
		{Kind: KindManual},
		{Kind: KindDaily, At: "02:30"},
		{Kind: KindWeekly, At: "04:00", Weekday: 0},
		{Kind: KindWeekly, At: "23:59", Weekday: 6},
		{Kind: KindInterval, Hours: 1},
		{Kind: KindInterval, Hours: 168},
		{Kind: KindCron, Cron: "0 */2 * * *"},
	}
	for _, s := range ok {
		if err := s.Validate(); err != nil {
			t.Errorf("%+v 应合法: %v", s, err)
		}
	}
	bad := []Spec{
		{Kind: KindDaily, At: "25:00"},
		{Kind: KindDaily, At: "02:60"},
		{Kind: KindDaily, At: ""},
		{Kind: KindDaily, At: "2:30"},
		{Kind: KindInterval, Hours: 0},
		{Kind: KindInterval, Hours: 169},
		{Kind: KindCron, Cron: "not a cron"},
		{Kind: KindCron, Cron: ""},
		{Kind: KindWeekly, At: "04:00", Weekday: 7},
		{Kind: KindWeekly, At: "04:00", Weekday: -1},
		{Kind: "bogus"},
	}
	for _, s := range bad {
		if err := s.Validate(); err == nil {
			t.Errorf("%+v 应被拒绝", s)
		}
	}
}
