// Package schedule 定义备份任务的调度规格。
package schedule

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
