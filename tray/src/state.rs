//! 引擎状态的汇总与判定（纯逻辑，不碰网络与界面）。
//!
//! 输入是一轮轮询拿到的 [`Snapshot`]（`/api/tasks` + `/api/status` + `/api/pause`），
//! 输出托盘要显示的东西：图标状态、悬停提示、面板行，以及「哪些任务刚变成失败」。

use std::collections::HashMap;

use serde::Deserialize;

/// `GET /api/tasks` 的一项（只取托盘用得到的字段）。
#[derive(Debug, Clone, PartialEq, Deserialize)]
pub struct Task {
    pub id: String,
    pub name: String,
    #[serde(default)]
    pub enabled: bool,
}

/// 备份运行中的进度。
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Progress {
    pub hashed_files: u64,
    pub hashed_bytes: u64,
    pub uploaded_bytes: u64,
}

/// 镜像运行中的进度。
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct MirrorProgress {
    pub checked_files: u64,
    pub transferred_files: u64,
    pub transferred_bytes: u64,
}

/// `GET /api/status` 的一项。
#[derive(Debug, Clone, PartialEq, Default, Deserialize)]
#[serde(rename_all = "camelCase", default)]
pub struct Status {
    pub task_id: String,
    pub running: bool,
    pub progress: Option<Progress>,
    pub mirror_progress: Option<MirrorProgress>,
    pub last_status: String,
    pub last_finished: Option<String>,
    pub blocked: bool,
    pub blocked_message: String,
    pub last_message: String,
}

/// 一轮轮询的结果。
#[derive(Debug, Clone, PartialEq, Default)]
pub struct Snapshot {
    pub tasks: Vec<Task>,
    pub statuses: Vec<Status>,
    pub paused: bool,
}

impl Snapshot {
    fn status_of(&self, task_id: &str) -> Option<&Status> {
        self.statuses.iter().find(|s| s.task_id == task_id)
    }
}

/// 托盘图标的四种状态。
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum IconState {
    Idle,
    Running,
    Error,
    Disconnected,
}

/// 任务是否处于「失败」一侧：失败、部分失败、被阻止（待确认）。
pub fn is_failing(s: &Status) -> bool {
    s.blocked || matches!(s.last_status.as_str(), "failed" | "partial" | "blocked")
}

/// 托盘眼中的引擎：连上了（带快照）、连不上、令牌不被接受。
#[derive(Debug, Clone, Copy)]
pub enum EngineView<'a> {
    Connected(&'a Snapshot),
    Disconnected,
    Unauthorized,
}

/// 图标状态。优先级：未连接（含认证失败）> 有错误 > 运行中 > 空闲。
pub fn icon_state(view: EngineView) -> IconState {
    let EngineView::Connected(snap) = view else {
        return IconState::Disconnected;
    };
    let statuses = || snap.tasks.iter().filter_map(|t| snap.status_of(&t.id));
    if statuses().any(is_failing) {
        IconState::Error
    } else if statuses().any(|s| s.running) {
        IconState::Running
    } else {
        IconState::Idle
    }
}

/// 悬停提示：「wind-filesync：N 个任务，R 个运行中，F 个失败」，暂停时追加「（已暂停）」。
pub fn tooltip(view: EngineView) -> String {
    let snap = match view {
        EngineView::Connected(s) => s,
        EngineView::Disconnected => return "wind-filesync：引擎未连接".to_string(),
        EngineView::Unauthorized => return "wind-filesync：认证失败（本机令牌）".to_string(),
    };
    let statuses: Vec<&Status> = snap
        .tasks
        .iter()
        .filter_map(|t| snap.status_of(&t.id))
        .collect();
    let running = statuses.iter().filter(|s| s.running).count();
    let failing = statuses.iter().filter(|s| is_failing(s)).count();
    let mut text = format!(
        "wind-filesync：{} 个任务，{} 个运行中，{} 个失败",
        snap.tasks.len(),
        running,
        failing
    );
    if snap.paused {
        text.push_str("（已暂停）");
    }
    text
}

/// 上次运行结果的中文名。
pub fn status_label(s: &Status) -> &'static str {
    if s.blocked {
        return "待确认";
    }
    match s.last_status.as_str() {
        "success" => "成功",
        "failed" => "失败",
        "partial" => "部分失败",
        "blocked" => "待确认",
        "canceled" => "已取消",
        "running" => "运行中",
        "" => "从未运行",
        _ => "未知",
    }
}

/// 任务最近的错误说明：`lastMessage`，没有则用拦截原因。
pub fn error_message(s: &Status) -> &str {
    if !s.last_message.is_empty() {
        &s.last_message
    } else {
        &s.blocked_message
    }
}

/// 变失败检测：记住上一轮各任务是否失败，报出「上一轮非失败、本轮失败」的任务。
/// 首轮只记录不报；上一轮不存在的任务（新建的）也不报。
#[derive(Debug, Default)]
pub struct FailureTracker {
    prev: Option<HashMap<String, bool>>,
}

/// 一条「刚变失败」的通知内容。
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct NewFailure {
    pub task_name: String,
    pub detail: String,
}

impl FailureTracker {
    pub fn update(&mut self, snap: &Snapshot) -> Vec<NewFailure> {
        let mut now = HashMap::new();
        let mut out = Vec::new();
        for task in &snap.tasks {
            let Some(st) = snap.status_of(&task.id) else {
                continue;
            };
            let failing = is_failing(st);
            now.insert(task.id.clone(), failing);
            let was_ok = self
                .prev
                .as_ref()
                .and_then(|p| p.get(&task.id))
                .is_some_and(|f| !f);
            if failing && was_ok {
                let msg = error_message(st);
                let detail = if msg.is_empty() {
                    status_label(st).to_string()
                } else {
                    msg.to_string()
                };
                out.push(NewFailure {
                    task_name: task.name.clone(),
                    detail,
                });
            }
        }
        self.prev = Some(now);
        out
    }
}

/// 面板里的一行。
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct PanelRow {
    pub id: String,
    pub name: String,
    /// 状态文案：运行中带进度，否则为上次结果。
    pub state: String,
    pub failing: bool,
    /// 上次完成时间（本地时区 `YYYY-MM-DD HH:mm`），从未完成为空。
    pub last_time: String,
    /// 最近错误，仅失败一侧的任务非空。
    pub error: String,
}

/// 由快照生成面板行，按任务列表顺序。
pub fn panel_rows(snap: &Snapshot) -> Vec<PanelRow> {
    snap.tasks
        .iter()
        .map(|t| {
            let st = snap.status_of(&t.id).cloned().unwrap_or_default();
            let mut state = if st.running {
                running_text(&st)
            } else {
                status_label(&st).to_string()
            };
            if !t.enabled {
                state.push_str("（已停用）");
            }
            let failing = is_failing(&st);
            PanelRow {
                id: t.id.clone(),
                name: t.name.clone(),
                state,
                failing,
                last_time: st
                    .last_finished
                    .as_deref()
                    .map(format_local_time)
                    .unwrap_or_default(),
                error: if failing {
                    error_message(&st).to_string()
                } else {
                    String::new()
                },
            }
        })
        .collect()
}

fn running_text(st: &Status) -> String {
    if let Some(p) = &st.progress {
        format!(
            "运行中 · 已扫描 {} 个文件，已上传 {}",
            p.hashed_files,
            human_bytes(p.uploaded_bytes)
        )
    } else if let Some(p) = &st.mirror_progress {
        format!(
            "运行中 · 已检查 {} 个，已传输 {} 个（{}）",
            p.checked_files,
            p.transferred_files,
            human_bytes(p.transferred_bytes)
        )
    } else {
        "运行中".to_string()
    }
}

/// 字节数的易读形式（1024 进制，一位小数）。
pub fn human_bytes(n: u64) -> String {
    const UNITS: [&str; 5] = ["B", "KB", "MB", "GB", "TB"];
    if n < 1024 {
        return format!("{n} B");
    }
    let mut v = n as f64;
    let mut i = 0;
    while v >= 1024.0 && i < UNITS.len() - 1 {
        v /= 1024.0;
        i += 1;
    }
    format!("{v:.1} {}", UNITS[i])
}

/// RFC 3339 时间转本地时区的 `YYYY-MM-DD HH:mm`；解析不了原样返回。
pub fn format_local_time(s: &str) -> String {
    format_time_in(s, &chrono::Local)
}

fn format_time_in<Tz: chrono::TimeZone>(s: &str, tz: &Tz) -> String
where
    Tz::Offset: std::fmt::Display,
{
    match chrono::DateTime::parse_from_rfc3339(s) {
        Ok(t) => t.with_timezone(tz).format("%Y-%m-%d %H:%M").to_string(),
        Err(_) => s.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn task(id: &str) -> Task {
        Task {
            id: id.into(),
            name: format!("任务{id}"),
            enabled: true,
        }
    }

    fn status(id: &str, last: &str) -> Status {
        Status {
            task_id: id.into(),
            last_status: last.into(),
            ..Default::default()
        }
    }

    fn snap(statuses: Vec<Status>) -> Snapshot {
        Snapshot {
            tasks: statuses.iter().map(|s| task(&s.task_id)).collect(),
            statuses,
            paused: false,
        }
    }

    #[test]
    fn icon_disconnected_when_no_snapshot() {
        assert_eq!(
            icon_state(EngineView::Disconnected),
            IconState::Disconnected
        );
    }

    #[test]
    fn icon_idle_when_all_ok() {
        let s = snap(vec![status("a", "success"), status("b", "")]);
        assert_eq!(icon_state(EngineView::Connected(&s)), IconState::Idle);
    }

    #[test]
    fn icon_running_when_any_running() {
        let mut r = status("b", "success");
        r.running = true;
        let s = snap(vec![status("a", "success"), r]);
        assert_eq!(icon_state(EngineView::Connected(&s)), IconState::Running);
    }

    #[test]
    fn icon_error_beats_running() {
        let mut r = status("b", "success");
        r.running = true;
        let s = snap(vec![status("a", "partial"), r]);
        assert_eq!(icon_state(EngineView::Connected(&s)), IconState::Error);
    }

    #[test]
    fn failing_covers_failed_partial_blocked_and_blocked_flag() {
        for last in ["failed", "partial", "blocked"] {
            assert!(is_failing(&status("a", last)), "{last}");
        }
        let mut b = status("a", "success");
        b.blocked = true;
        assert!(is_failing(&b));
        assert!(!is_failing(&status("a", "canceled")));
        assert!(!is_failing(&status("a", "")));
    }

    #[test]
    fn statuses_of_unknown_tasks_are_ignored() {
        let mut s = snap(vec![status("a", "success")]);
        s.statuses.push(status("ghost", "failed"));
        assert_eq!(icon_state(EngineView::Connected(&s)), IconState::Idle);
    }

    #[test]
    fn tooltip_counts_tasks_running_and_failed() {
        let mut r = status("b", "success");
        r.running = true;
        let s = snap(vec![status("a", "failed"), r, status("c", "success")]);
        assert_eq!(
            tooltip(EngineView::Connected(&s)),
            "wind-filesync：3 个任务，1 个运行中，1 个失败"
        );
    }

    #[test]
    fn tooltip_appends_paused() {
        let mut s = snap(vec![status("a", "success")]);
        s.paused = true;
        assert_eq!(
            tooltip(EngineView::Connected(&s)),
            "wind-filesync：1 个任务，0 个运行中，0 个失败（已暂停）"
        );
    }

    #[test]
    fn tooltip_disconnected() {
        assert_eq!(
            tooltip(EngineView::Disconnected),
            "wind-filesync：引擎未连接"
        );
    }

    #[test]
    fn unauthorized_shows_auth_failure_with_disconnected_icon() {
        assert_eq!(
            tooltip(EngineView::Unauthorized),
            "wind-filesync：认证失败（本机令牌）"
        );
        assert_eq!(
            icon_state(EngineView::Unauthorized),
            IconState::Disconnected
        );
    }

    #[test]
    fn tracker_first_round_reports_nothing() {
        let mut t = FailureTracker::default();
        assert!(t.update(&snap(vec![status("a", "failed")])).is_empty());
    }

    #[test]
    fn tracker_reports_transition_to_failed_once() {
        let mut t = FailureTracker::default();
        t.update(&snap(vec![status("a", "success"), status("b", "success")]));
        let mut f = status("a", "failed");
        f.last_message = "磁盘已满".into();
        let got = t.update(&snap(vec![f.clone(), status("b", "success")]));
        assert_eq!(
            got,
            vec![NewFailure {
                task_name: "任务a".into(),
                detail: "磁盘已满".into()
            }]
        );
        // 仍然失败：不再重复报。
        assert!(t.update(&snap(vec![f, status("b", "success")])).is_empty());
    }

    #[test]
    fn tracker_reports_blocked_with_status_label_when_no_message() {
        let mut t = FailureTracker::default();
        t.update(&snap(vec![status("a", "success")]));
        let mut b = status("a", "blocked");
        b.blocked = true;
        let got = t.update(&snap(vec![b]));
        assert_eq!(got[0].detail, "待确认");
    }

    #[test]
    fn tracker_ignores_tasks_new_this_round() {
        let mut t = FailureTracker::default();
        t.update(&snap(vec![status("a", "success")]));
        let got = t.update(&snap(vec![status("a", "success"), status("n", "failed")]));
        assert!(got.is_empty());
    }

    #[test]
    fn tracker_reports_again_after_recovery() {
        let mut t = FailureTracker::default();
        t.update(&snap(vec![status("a", "failed")]));
        t.update(&snap(vec![status("a", "success")]));
        assert_eq!(t.update(&snap(vec![status("a", "partial")])).len(), 1);
    }

    #[test]
    fn panel_rows_show_progress_time_and_error() {
        let mut run = status("a", "success");
        run.running = true;
        run.progress = Some(Progress {
            hashed_files: 12,
            hashed_bytes: 0,
            uploaded_bytes: 2048,
        });
        let mut bad = status("b", "failed");
        bad.last_message = "连接超时".into();
        bad.last_finished = Some("2026-12-11T08:05:00Z".into());
        let mut s = snap(vec![run, bad, status("c", "success")]);
        s.tasks[2].enabled = false;
        let rows = panel_rows(&s);
        assert_eq!(rows[0].state, "运行中 · 已扫描 12 个文件，已上传 2.0 KB");
        assert_eq!(rows[1].state, "失败");
        assert!(rows[1].failing);
        assert_eq!(rows[1].error, "连接超时");
        assert_eq!(rows[1].last_time, format_local_time("2026-12-11T08:05:00Z"));
        assert_eq!(rows[2].state, "成功（已停用）");
        assert_eq!(rows[2].error, "");
        assert_eq!(rows[2].last_time, "");
    }

    #[test]
    fn panel_row_for_task_without_status_is_never_run() {
        let s = Snapshot {
            tasks: vec![task("x")],
            ..Default::default()
        };
        assert_eq!(panel_rows(&s)[0].state, "从未运行");
    }

    #[test]
    fn time_formatting_converts_timezone() {
        let tz = chrono::FixedOffset::east_opt(8 * 3600).unwrap();
        assert_eq!(
            format_time_in("2026-12-11T16:30:59.123Z", &tz),
            "2026-12-12 00:30"
        );
        assert_eq!(format_time_in("garbage", &tz), "garbage");
    }

    #[test]
    fn human_bytes_units() {
        assert_eq!(human_bytes(0), "0 B");
        assert_eq!(human_bytes(1536), "1.5 KB");
        assert_eq!(human_bytes(5 * 1024 * 1024 * 1024), "5.0 GB");
    }

    #[test]
    fn status_json_parses_with_nulls_and_missing_last_message() {
        let raw = r#"[{"taskId":"t1","running":false,"pending":false,"nextRun":null,
            "progress":null,"lastStatus":"failed","lastFinished":"2026-12-11T08:00:00Z",
            "blocked":false,"blockedMessage":"","watchDegraded":false,"mirrorProgress":null}]"#;
        let v: Vec<Status> = serde_json::from_str(raw).unwrap();
        assert_eq!(v[0].last_status, "failed");
        assert_eq!(v[0].last_message, "");
        assert!(v[0].progress.is_none());
    }
}
