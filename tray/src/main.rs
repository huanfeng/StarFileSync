//! starfilesync-tray：StarFileSync 的桌面托盘。
//!
//! 零窗口常驻（windui `run_resident`）：托盘图标显示四种状态，悬停看汇总，左键开面板，
//! 右键菜单操作。后台线程每 3 秒拉取引擎状态，经 `App::channel` 送回 UI 线程。
//!
//! `STARFILESYNC_TRAY_SELFTEST=1`：不建托盘，只跑一轮「读配置→读令牌→拉取状态→打印」后退出。
#![cfg_attr(windows, windows_subsystem = "windows")]

#[cfg(windows)]
mod autostart;
mod brand;
mod client;
mod engine;
mod icon;
mod panel;
mod state;
#[cfg(any(windows, test))]
#[cfg_attr(not(windows), allow(dead_code))]
mod update;

use std::panic::{catch_unwind, AssertUnwindSafe};
use std::sync::{Arc, Mutex};
use std::time::{Duration, Instant};

use windui::prelude::*;

use crate::client::{ApiError, Client};
use crate::engine::{EngineProcess, TrayConfig};
use crate::panel::PanelView;
use crate::state::{EngineView, FailureTracker, IconState, Snapshot};

const APP_ID: &str = "StarFileSync-tray";
const POLL_EVERY: Duration = Duration::from_secs(3);
/// 连续失败这么多次才算「引擎未连接」，偶发一次超时不闪图标。
const DISCONNECT_AFTER: u32 = 2;
/// 引擎意外退出后，两次重新拉起之间的最短间隔。
const RESTART_EVERY: Duration = Duration::from_secs(30);

/// 后台线程送回 UI 线程的消息。
enum Msg {
    Snapshot(Snapshot),
    Disconnected,
    Unauthorized,
    Notice { title: String, body: String },
}

/// 托盘拉起的引擎子进程，以及「正在关闭」标志（置位后不再拉起新的）。
#[derive(Default)]
struct EngineSlot {
    proc: Option<EngineProcess>,
    closing: bool,
}

type SharedSlot = Arc<Mutex<EngineSlot>>;

fn main() {
    if std::env::var("STARFILESYNC_TRAY_SELFTEST").as_deref() == Ok("1") {
        std::process::exit(selftest());
    }
    // 第二实例把 argv 交给第一实例（它会打开面板）后直接退出，不读配置、不碰引擎。
    if windui::claim_instance(APP_ID) == windui::InstanceRole::Handoff {
        return;
    }

    let (cfg, cfg_error) = load_config_or_default();
    let client = Client::new(&cfg.url, &cfg.data_dir);
    let engine: SharedSlot = Arc::default();

    // panic 也要走到下面的收尾：否则拉起的引擎成了孤儿。（进程被强杀、或 panic 在 FFI
    // 边界处直接 abort 时，由 Linux 的 PDEATHSIG / Windows 的 Job Object 兜底。）
    let result = catch_unwind(AssertUnwindSafe(|| {
        run_tray(cfg, client, engine.clone(), cfg_error)
    }));

    // 先挂「正在关闭」再取子进程：此后轮询线程不会再拉起新的引擎。
    // 只结束自己拉起的引擎；外部启动的引擎不在槽里。
    let proc = {
        let mut slot = engine.lock().unwrap_or_else(|e| e.into_inner());
        slot.closing = true;
        slot.proc.take()
    };
    if let Some(p) = proc {
        p.stop();
    }
    match result {
        Ok(true) => {}
        Ok(false) => {
            eprintln!(
                "[starfilesync-tray] 托盘没能启动（没有可用的图形会话，或当前平台不支持常驻模式）"
            );
            std::process::exit(1);
        }
        Err(_) => std::process::exit(101),
    }
}

/// 读配置；出错时退回默认值并返回错误说明（启动后以通知告知用户）。
fn load_config_or_default() -> (TrayConfig, Option<String>) {
    match engine::load_config(engine::config_path().as_deref()) {
        Ok(c) => (c, None),
        Err(e) => {
            eprintln!("[starfilesync-tray] {e}；改用默认配置");
            let c = TrayConfig::parse("", engine::default_data_dir()).expect("空配置必然可解析");
            (c, Some(e))
        }
    }
}

/// 建托盘并进入常驻消息循环，返回 `run_resident` 的结果。
fn run_tray(
    cfg: TrayConfig,
    client: Client,
    engine: SharedSlot,
    cfg_error: Option<String>,
) -> bool {
    let url = cfg.url.clone();
    let view = PanelView::new();
    let paused = signal(false);
    let notify_on = signal(true);

    let mut app = App::resident("StarFileSync");
    let handle = app.tray_handle();

    let mut ui = UiState {
        handle,
        view,
        icon: IconState::Disconnected,
        tooltip: String::new(),
        tracker: FailureTracker::default(),
    };
    let tx = app.channel::<Msg>(move |_ctx, msg| match msg {
        Msg::Snapshot(s) => {
            if paused.get() != s.paused {
                paused.set(s.paused);
            }
            ui.show(EngineView::Connected(&s));
            let failures = ui.tracker.update(&s);
            if notify_on.get() {
                for f in failures {
                    ui.handle
                        .notify("任务失败", format!("{}：{}", f.task_name, f.detail));
                }
            }
        }
        Msg::Disconnected => ui.show(EngineView::Disconnected),
        Msg::Unauthorized => ui.show(EngineView::Unauthorized),
        Msg::Notice { title, body } => ui.handle.notify(title, body),
    });

    // 第二实例：回程通道里打开面板（single_instance 回调不收 ctx）。
    let open_url = url.clone();
    let open_panel = app.channel::<Vec<String>>(move |ctx, _argv| {
        ctx.open_window(panel::window(view, open_url.clone()));
    });

    let tray = build_tray(&url, view, paused, notify_on, &client, &tx);
    let app = app.tray(tray).single_instance(APP_ID, move |argv| {
        let _ = open_panel.send(argv);
    });

    if let Some(e) = cfg_error {
        let _ = tx.send(Msg::Notice {
            title: "托盘配置有误，已使用默认值".into(),
            body: e,
        });
    }
    {
        let tx = tx.clone();
        std::thread::spawn(move || poll_loop(client, cfg, engine, tx));
    }
    app.run_resident()
}

fn build_tray(
    url: &str,
    view: PanelView,
    paused: Signal<bool>,
    notify_on: Signal<bool>,
    client: &Client,
    tx: &Sender<Msg>,
) -> Tray {
    let (u1, u2, u3) = (url.to_string(), url.to_string(), url.to_string());
    let (c_run, c_pause) = (client.clone(), client.clone());
    let (tx_run, tx_pause) = (tx.clone(), tx.clone());
    #[cfg_attr(not(windows), allow(unused_mut))]
    let mut settings = vec![TrayMenuItem::check(
        "失败时通知",
        notify_on,
        move |_ctx| {
            notify_on.set(!notify_on.get());
        },
    )];
    #[cfg(windows)]
    {
        let auto = signal(autostart::enabled());
        let tx = tx.clone();
        settings.push(TrayMenuItem::check(
            "开机自动启动",
            auto,
            move |_ctx| {
                let next = !auto.get();
                match autostart::set(next) {
                    Ok(()) => auto.set(next),
                    Err(e) => {
                        let _ = tx.send(Msg::Notice {
                            title: "设置开机自动启动失败".into(),
                            body: e.to_string(),
                        });
                    }
                }
            },
        ));
    }
    let mut menu = vec![
        TrayMenuItem::item("打开 Web 配置", move |_ctx| {
            windui::platform::open_url(&u3)
        }),
        TrayMenuItem::item("立即运行全部", move |_ctx| {
            let (c, tx) = (c_run.clone(), tx_run.clone());
            std::thread::spawn(move || {
                let (title, body) = match c.run_all() {
                    Ok(n) => ("立即运行全部", format!("已触发 {n} 个任务")),
                    Err(e) => ("立即运行全部失败", e.to_string()),
                };
                let _ = tx.send(Msg::Notice {
                    title: title.into(),
                    body,
                });
            });
        }),
        TrayMenuItem::check("暂停所有任务", paused, move |_ctx| {
            let next = !paused.get();
            // 先改勾选，请求失败时下一轮轮询会按引擎的真实状态改回来。
            paused.set(next);
            let (c, tx) = (c_pause.clone(), tx_pause.clone());
            std::thread::spawn(move || {
                if let Err(e) = c.set_paused(next) {
                    let what = if next { "暂停" } else { "恢复" };
                    let _ = tx.send(Msg::Notice {
                        title: format!("{what}失败"),
                        body: e.to_string(),
                    });
                }
            });
        }),
    ];
    menu.append(&mut settings);
    #[cfg(windows)]
    menu.push(update_item(tx));
    menu.push(TrayMenuItem::separator());
    menu.push(TrayMenuItem::item("退出", |ctx| ctx.quit()));
    Tray::new()
        .tooltip("StarFileSync：正在连接引擎…")
        .icon_rgba(icon::SIZE, icon::SIZE, &icon::rgba(IconState::Disconnected))
        .on_left_click(move |ctx| ctx.open_window(panel::window(view, u1.clone())))
        .on_notification_click(move |_ctx, _tag| windui::platform::open_url(&u2))
        .menu(menu)
}

/// 「检查更新」：第一次点只检查并通知结果，发现新版本后再点一次才安装。
#[cfg(windows)]
fn update_item(tx: &Sender<Msg>) -> TrayMenuItem {
    let tx = tx.clone();
    let found: Arc<Mutex<Option<String>>> = Arc::default();
    TrayMenuItem::item("检查更新", move |_ctx| {
        let (tx, found) = (tx.clone(), found.clone());
        std::thread::spawn(move || {
            let Ok(exe) = std::env::current_exe() else {
                return;
            };
            // 持锁到检查结束：连点时后一次等前一次的结果，不会重复安装。
            let mut found = found.lock().unwrap_or_else(|e| e.into_inner());
            let (title, body) = if let Some(v) = found.take() {
                match update::install(&exe) {
                    Ok(()) => return,
                    Err(e) => (format!("更新到 {v} 失败"), e.to_string()),
                }
            } else {
                match update::check() {
                    Err(e) => ("检查更新失败".into(), e),
                    Ok(None) => (
                        "已是最新版本".into(),
                        format!("当前版本 {}", update::VERSION),
                    ),
                    Ok(Some(v)) if update::is_scoop(&exe) => (
                        format!("发现新版本 {v}"),
                        "请先退出托盘，再运行 scoop update starfilesync".into(),
                    ),
                    Ok(Some(v)) => {
                        let title = format!("发现新版本 {v}");
                        *found = Some(v);
                        (title, "再点一次「检查更新」即可安装，期间托盘会重启".into())
                    }
                }
            };
            let _ = tx.send(Msg::Notice { title, body });
        });
    })
}

/// UI 线程上的托盘显示状态：只在变化时换图标 / 提示。
struct UiState {
    handle: TrayHandle,
    view: PanelView,
    icon: IconState,
    tooltip: String,
    tracker: FailureTracker,
}

impl UiState {
    fn show(&mut self, view: EngineView) {
        let icon = state::icon_state(view);
        if icon != self.icon {
            self.icon = icon;
            self.handle
                .set_icon_rgba(icon::SIZE, icon::SIZE, &icon::rgba(icon));
        }
        let tip = state::tooltip(view);
        if tip != self.tooltip {
            self.handle.set_tooltip(tip.clone());
            self.view.header.set(tip.clone());
            self.tooltip = tip;
        }
        let rows = match view {
            EngineView::Connected(s) => state::panel_rows(s),
            _ => Vec::new(),
        };
        if self.view.rows.with(|r| *r != rows) {
            self.view.rows.set(rows);
        }
    }
}

/// 后台轮询：先确保引擎可连（必要时拉起），然后每 3 秒拉一轮快照。
fn poll_loop(client: Client, cfg: TrayConfig, engine: SharedSlot, tx: Sender<Msg>) {
    {
        // 拉起期间持锁：此时退出的话，主线程会等拉起结束再把子进程收掉；
        // 主线程已先挂上「正在关闭」的话，这里就不再拉起。
        let mut slot = engine.lock().unwrap_or_else(|e| e.into_inner());
        if slot.closing {
            // 本线程没拉起过引擎，返回无妨；但统一停住更不容易在日后改坏。
            park_forever();
        }
        match engine::ensure_running(&client, &cfg) {
            Ok(p) => slot.proc = p,
            Err(e) => eprintln!("[starfilesync-tray] {e}"),
        }
    }
    let mut failures = 0u32;
    let mut last_restart: Option<Instant> = None;
    loop {
        if let Some(notice) = restart_if_dead(&client, &cfg, &engine, &mut last_restart) {
            let _ = tx.send(notice);
        }
        let msg = match client.snapshot() {
            Ok(s) => {
                failures = 0;
                Some(Msg::Snapshot(s))
            }
            Err(e) => {
                failures += 1;
                if failures == DISCONNECT_AFTER {
                    eprintln!("[starfilesync-tray] 连接引擎失败：{e}");
                }
                (failures >= DISCONNECT_AFTER).then_some(match e {
                    ApiError::Unauthorized => Msg::Unauthorized,
                    _ => Msg::Disconnected,
                })
            }
        };
        let ui_gone = msg.is_some_and(|m| tx.send(m).is_err());
        if ui_gone || engine.lock().unwrap_or_else(|e| e.into_inner()).closing {
            park_forever();
        }
        std::thread::sleep(POLL_EVERY);
    }
}

/// 托盘拉起的引擎意外退出时重新拉起它，否则备份会无声地停掉。返回要告知用户的通知。
///
/// 只管自己拉起的引擎：外部启动的引擎退出多半是用户有意为之。
fn restart_if_dead(
    client: &Client,
    cfg: &TrayConfig,
    engine: &SharedSlot,
    last: &mut Option<Instant>,
) -> Option<Msg> {
    let mut slot = engine.lock().unwrap_or_else(|e| e.into_inner());
    if slot.closing || last.is_some_and(|t| t.elapsed() < RESTART_EVERY) {
        return None;
    }
    let status = slot.proc.as_mut()?.exited()?;
    eprintln!("[starfilesync-tray] 引擎意外退出（{status}），重新拉起");
    *last = Some(Instant::now());
    match engine::ensure_running(client, cfg) {
        Ok(Some(p)) => {
            slot.proc = Some(p);
            Some(Msg::Notice {
                title: "备份引擎已重新启动".into(),
                body: format!("引擎意外退出（{status}），已自动恢复。"),
            })
        }
        // 有别的引擎接管了端口：不再归托盘管。
        Ok(None) => {
            slot.proc = None;
            None
        }
        // 保留已退出的子进程记录，过一会儿再试。
        Err(e) => Some(Msg::Notice {
            title: "备份引擎启动失败".into(),
            body: e,
        }),
    }
}

/// 让本线程活到进程结束、不再做事。
///
/// 引擎是本线程拉起的，Linux 的 `PR_SET_PDEATHSIG` 绑的是「拉起它的线程」：线程一结束，
/// 内核就给引擎补发一个 SIGTERM。引擎收到第一个 SIGTERM（主线程 `stop`）后已恢复默认
/// 信号处理，这第二个会把还在优雅收尾的引擎直接杀掉。所以退出流程里本线程绝不能返回。
fn park_forever() -> ! {
    loop {
        std::thread::park();
    }
}

/// 自检：读配置→读令牌→（必要时拉起引擎）→拉取一轮状态→打印提示与图标状态。
fn selftest() -> i32 {
    let cfg = match engine::load_config(engine::config_path().as_deref()) {
        Ok(c) => c,
        Err(e) => {
            println!("配置：错误：{e}");
            return 2;
        }
    };
    println!("配置：url={} data_dir={}", cfg.url, cfg.data_dir.display());
    let client = Client::new(&cfg.url, &cfg.data_dir);
    println!(
        "令牌：{}",
        if client.has_token() {
            "已读取"
        } else {
            "未找到"
        }
    );
    let proc = engine::ensure_running(&client, &cfg).unwrap_or_else(|e| {
        println!("引擎：{e}");
        None
    });
    if proc.is_some() {
        println!(
            "引擎：已由托盘拉起（令牌{}）",
            if client.has_token() {
                "已重读"
            } else {
                "仍未找到"
            }
        );
    }
    match client.info() {
        Ok(i) => println!(
            "信息：version={} nodeName={} dataDir={}",
            i.version, i.node_name, i.data_dir
        ),
        Err(e) => println!("信息：{e}"),
    }
    let code = match client.snapshot() {
        Ok(s) => {
            let view = EngineView::Connected(&s);
            println!("提示：{}", state::tooltip(view));
            println!("图标：{:?}", state::icon_state(view));
            println!("暂停：{}", s.paused);
            for r in state::panel_rows(&s) {
                println!(
                    "任务：{} | {} | {} | {}",
                    r.name,
                    r.state,
                    if r.last_time.is_empty() {
                        "—"
                    } else {
                        &r.last_time
                    },
                    r.error
                );
            }
            0
        }
        Err(e) => {
            println!("状态：{e}");
            let view = match e {
                ApiError::Unauthorized => EngineView::Unauthorized,
                _ => EngineView::Disconnected,
            };
            println!("提示：{}", state::tooltip(view));
            println!("图标：{:?}", state::icon_state(view));
            1
        }
    };
    if let Some(p) = proc {
        p.stop();
    }
    code
}
