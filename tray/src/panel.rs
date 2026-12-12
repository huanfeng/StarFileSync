//! 左键面板：逐个列出任务的名称、状态、上次时间与最近错误，底部「打开 Web 配置」。
//!
//! 面板只读信号；信号由轮询回调（UI 线程）写入，面板开着时随之刷新。

use windui::prelude::*;

use crate::state::PanelRow;

pub const KEY: &str = "panel";

/// 面板绑定的信号（`Copy` 句柄，托盘回调与面板共用一份）。
#[derive(Clone, Copy)]
pub struct PanelView {
    /// 顶部汇总（与悬停提示同文）。
    pub header: Signal<String>,
    pub rows: Signal<Vec<PanelRow>>,
}

impl PanelView {
    pub fn new() -> Self {
        Self {
            header: signal("wind-filesync：正在连接引擎…".to_string()),
            rows: signal(Vec::new()),
        }
    }
}

/// 面板窗口请求（单例：已开着就激活它）。
pub fn window(view: PanelView, url: String) -> WindowRequest {
    Window::new("wind-filesync", 420, 360)
        .single(KEY)
        .centered(true)
        .min_size(320, 240)
        .content(move || {
            Element::col()
                .fill()
                .padding(16)
                .spacing(10)
                .child(
                    Element::label(view.header)
                        .font_size(14.0)
                        .font_weight(600)
                        .fg_role(Role::Text)
                        .width_match(),
                )
                .child(
                    Element::list_signal(view.rows, |r: &PanelRow| r.id.clone(), row)
                        .width_match()
                        .weight(1.0),
                )
                .child(
                    Element::row()
                        .width_match()
                        .child(Element::flex_spacer())
                        .child(
                            Element::button("打开 Web 配置")
                                .on_click(move |ctx| ctx.open_url(&url)),
                        ),
                )
        })
}

fn row(r: PanelRow) -> Element {
    let state_role = if r.failing {
        Role::Danger
    } else {
        Role::TextMuted
    };
    let mut card = Element::col()
        .width_match()
        .padding_xy(10, 8)
        .spacing(4)
        .corner(6.0)
        .border_role(Role::Border, 1)
        .bg_role(Role::Surface)
        .child(
            Element::label(r.name)
                .font_size(13.0)
                .font_weight(600)
                .fg_role(Role::Text)
                .width_match()
                .max_lines(1),
        )
        .child(
            Element::row()
                .width_match()
                .spacing(8)
                .child(
                    Element::label(r.state)
                        .font_size(12.0)
                        .fg_role(state_role)
                        .weight(1.0)
                        .max_lines(1),
                )
                .child(
                    Element::label(if r.last_time.is_empty() {
                        "—".to_string()
                    } else {
                        r.last_time
                    })
                    .font_size(12.0)
                    .fg_role(Role::TextSubtle),
                ),
        );
    if !r.error.is_empty() {
        card = card.child(
            Element::label(r.error)
                .font_size(12.0)
                .fg_role(Role::Danger)
                .width_match()
                .max_lines(3),
        );
    }
    // 卡片之间留缝：list_signal 的滚动容器本身不带间距。
    Element::col().width_match().padding_xy(0, 3).child(card)
}
