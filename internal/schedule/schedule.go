// Package schedule 定义备份任务的调度规格。
package schedule

import (
	"fmt"
	"time"

	"github.com/robfig/cron/v3"
)

// Kind 是调度类型。
type Kind string

const (
	KindManual   Kind = "manual"
	KindDaily    Kind = "daily"
	KindWeekly   Kind = "weekly"
	KindInterval Kind = "interval"
	KindCron     Kind = "cron"
)

// Spec 描述任务的触发方式。
type Spec struct {
	Kind    Kind   `json:"kind"`
	At      string `json:"at,omitempty"`
	Weekday int    `json:"weekday,omitempty"`
	Hours   int    `json:"hours,omitempty"`
	Cron    string `json:"cron,omitempty"`
}

// parseAt 解析 "HH:MM"，严格要求两位数字。
func parseAt(at string) (hour, minute int, err error) {
	t, err := time.Parse("15:04", at)
	if err != nil || len(at) != 5 {
		return 0, 0, fmt.Errorf("时间 %q 格式应为 HH:MM", at)
	}
	return t.Hour(), t.Minute(), nil
}

// cronExpr 把 daily/weekly/cron 转换为 5 字段 cron 表达式。
func (s Spec) cronExpr() (string, error) {
	switch s.Kind {
	case KindDaily:
		h, m, err := parseAt(s.At)
		if err != nil {
			return "", err
		}
		return fmt.Sprintf("%d %d * * *", m, h), nil
	case KindWeekly:
		h, m, err := parseAt(s.At)
		if err != nil {
			return "", err
		}
		if s.Weekday < 0 || s.Weekday > 6 {
			return "", fmt.Errorf("weekday %d 超出范围 0..6", s.Weekday)
		}
		return fmt.Sprintf("%d %d * * %d", m, h, s.Weekday), nil
	case KindCron:
		if s.Cron == "" {
			return "", fmt.Errorf("cron 表达式不能为空")
		}
		return s.Cron, nil
	}
	return "", fmt.Errorf("调度类型 %q 不使用 cron 表达式", s.Kind)
}

// Validate 检查规格是否合法。
func (s Spec) Validate() error {
	switch s.Kind {
	case KindManual:
		return nil
	case KindInterval:
		if s.Hours < 1 || s.Hours > 168 {
			return fmt.Errorf("hours %d 超出范围 1..168", s.Hours)
		}
		return nil
	case KindDaily, KindWeekly, KindCron:
		expr, err := s.cronExpr()
		if err != nil {
			return err
		}
		if _, err := cron.ParseStandard(expr); err != nil {
			return fmt.Errorf("cron 表达式 %q 非法: %w", expr, err)
		}
		return nil
	}
	return fmt.Errorf("未知调度类型 %q", s.Kind)
}

// Next 返回 after 之后的下一次运行时间，按 after 所在时区计算。
// manual 或规格非法时返回 false。
func (s Spec) Next(after time.Time) (time.Time, bool) {
	if s.Validate() != nil {
		return time.Time{}, false
	}
	switch s.Kind {
	case KindInterval:
		return after.Add(time.Duration(s.Hours) * time.Hour), true
	case KindDaily, KindWeekly, KindCron:
		expr, _ := s.cronExpr()
		sched, err := cron.ParseStandard(expr)
		if err != nil {
			return time.Time{}, false
		}
		return sched.Next(after), true
	}
	return time.Time{}, false
}
