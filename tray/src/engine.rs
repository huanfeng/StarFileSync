//! 托盘配置读取，以及拉起 / 停止引擎子进程。

use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

use serde::Deserialize;

use crate::client::{ApiError, Client};

pub const DEFAULT_URL: &str = "http://127.0.0.1:8730";

/// `<配置目录>/starfilesync/tray.toml` 的内容，缺省字段取默认值。
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct TrayConfig {
    pub url: String,
    pub data_dir: PathBuf,
}

#[derive(Deserialize, Default)]
#[serde(deny_unknown_fields)]
struct RawConfig {
    url: Option<String>,
    data_dir: Option<PathBuf>,
}

impl TrayConfig {
    /// 用给定的默认数据目录解析配置文本。
    pub fn parse(text: &str, default_data_dir: PathBuf) -> Result<Self, String> {
        let raw: RawConfig =
            toml::from_str(text).map_err(|e| format!("tray.toml 格式错误：{e}"))?;
        let url = raw.url.unwrap_or_else(|| DEFAULT_URL.to_string());
        Ok(Self {
            url: url.trim_end_matches('/').to_string(),
            data_dir: raw.data_dir.unwrap_or(default_data_dir),
        })
    }
}

/// 配置文件路径：`STARFILESYNC_TRAY_CONFIG` 环境变量优先，否则 `<配置目录>/starfilesync/tray.toml`。
pub fn config_path() -> Option<PathBuf> {
    if let Some(p) = std::env::var_os("STARFILESYNC_TRAY_CONFIG") {
        return Some(PathBuf::from(p));
    }
    dirs::config_dir().map(|d| d.join("starfilesync").join("tray.toml"))
}

/// 引擎的默认数据目录，与 `internal/config` 一致：`<用户配置目录>/starfilesync`。
pub fn default_data_dir() -> PathBuf {
    dirs::config_dir()
        .map(|d| d.join("starfilesync"))
        .unwrap_or_else(|| PathBuf::from("starfilesync"))
}

/// 读配置。文件不存在 → 默认值；读不了或格式错 → `Err`（附说明）。
pub fn load_config(path: Option<&Path>) -> Result<TrayConfig, String> {
    let Some(path) = path else {
        return TrayConfig::parse("", default_data_dir());
    };
    match std::fs::read_to_string(path) {
        Ok(text) => TrayConfig::parse(&text, default_data_dir())
            .map_err(|e| format!("{}：{e}", path.display())),
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => {
            TrayConfig::parse("", default_data_dir())
        }
        Err(e) => Err(format!("读取 {} 失败：{e}", path.display())),
    }
}

/// 从 `http://host:port/...` 取端口；没写端口按 scheme 的默认端口。
pub fn url_port(url: &str) -> Option<u16> {
    let (scheme, rest) = url.split_once("://")?;
    let default = match scheme {
        "http" => 80,
        "https" => 443,
        _ => return None,
    };
    let authority = rest.split('/').next().unwrap_or("");
    // IPv6 字面量 `[::1]:8731`：端口在右方括号之后。
    let after_host = match authority.rfind(']') {
        Some(i) => &authority[i + 1..],
        None => authority,
    };
    match after_host.rsplit_once(':') {
        Some((_, port)) => port.parse().ok(),
        None => Some(default),
    }
}

/// 托盘可执行文件旁边的引擎程序（`starfilesync` / `starfilesync.exe`）。
pub fn sibling_engine() -> Option<PathBuf> {
    let exe = std::env::current_exe().ok()?;
    let name = if cfg!(windows) {
        "starfilesync.exe"
    } else {
        "starfilesync"
    };
    let p = exe.parent()?.join(name);
    p.is_file().then_some(p)
}

/// 托盘自己拉起的引擎子进程。外部启动的引擎不会有这个值，托盘也就不会去动它。
///
/// 托盘异常结束（崩溃、被强杀）时引擎也要跟着结束，否则它成了孤儿，下次启动又被当成
/// 外部引擎、再也不会被收掉：Linux 用 `PR_SET_PDEATHSIG`，Windows 用 Job Object。
pub struct EngineProcess {
    child: Child,
    /// 带 `KILL_ON_JOB_CLOSE` 的 Job：句柄随托盘进程关闭时，系统结束其中的引擎。
    #[cfg(windows)]
    _job: Option<win_job::Job>,
}

impl EngineProcess {
    /// 以 `--listen 127.0.0.1:<port> --data-dir <data_dir>` 拉起引擎。
    pub fn spawn(exe: &Path, port: u16, data_dir: &Path) -> std::io::Result<Self> {
        let mut cmd = Command::new(exe);
        cmd.arg("--listen")
            .arg(format!("127.0.0.1:{port}"))
            .arg("--data-dir")
            .arg(data_dir)
            .stdin(Stdio::null());
        #[cfg(target_os = "linux")]
        {
            use std::os::unix::process::CommandExt;
            // 拉起引擎的「线程」结束时，内核给引擎发 SIGTERM（PDEATHSIG 按线程而非进程触发）。
            // 调用方须保证拉起线程活到进程结束：托盘里是轮询线程（退出流程中 park 住，
            // 见 main.rs `park_forever`），自检里是主线程。
            let parent = std::process::id();
            // SAFETY: pre_exec 闭包在 fork 后、exec 前运行；prctl / getppid / _exit 都是
            // async-signal-safe 的系统调用，闭包不分配内存。
            unsafe {
                cmd.pre_exec(move || {
                    if libc::prctl(libc::PR_SET_PDEATHSIG, libc::SIGTERM) != 0 {
                        return Err(std::io::Error::last_os_error());
                    }
                    // 经典竞态：托盘在 fork 与 prctl 之间就已退出时，信号不会再来，
                    // 此时父进程已变（被收养），直接退出，免得成为孤儿。
                    if libc::getppid() as u32 != parent {
                        libc::_exit(1);
                    }
                    Ok(())
                });
            }
        }
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x0800_0000;
            cmd.creation_flags(CREATE_NO_WINDOW);
            // 图形程序没有控制台，不重定向的话引擎日志会全部丢失。
            if let Ok(log) = open_log(data_dir) {
                cmd.stdout(log.try_clone()?).stderr(log);
            }
        }
        let child = cmd.spawn()?;
        #[cfg(windows)]
        let _job = match win_job::Job::kill_on_close(&child) {
            Ok(j) => Some(j),
            Err(e) => {
                eprintln!(
                    "[starfilesync-tray] 无法把引擎放进 Job Object（托盘异常退出时引擎可能残留）：{e}"
                );
                None
            }
        };
        Ok(Self {
            child,
            #[cfg(windows)]
            _job,
        })
    }

    /// 子进程已退出时返回其退出状态。
    pub fn exited(&mut self) -> Option<std::process::ExitStatus> {
        self.child.try_wait().ok().flatten()
    }

    /// 结束子进程：Unix 先 SIGTERM，等至多 5 秒仍未退出再强杀；Windows 直接结束。
    pub fn stop(mut self) {
        if let Ok(Some(_)) = self.child.try_wait() {
            return;
        }
        #[cfg(unix)]
        {
            let sent = Command::new("kill")
                .arg("-TERM")
                .arg(self.child.id().to_string())
                .status()
                .is_ok_and(|s| s.success());
            if sent {
                let deadline = Instant::now() + Duration::from_secs(5);
                while Instant::now() < deadline {
                    if let Ok(Some(status)) = self.child.try_wait() {
                        eprintln!("[starfilesync-tray] 引擎已退出（{status}）");
                        return;
                    }
                    std::thread::sleep(Duration::from_millis(100));
                }
            }
        }
        if let Err(e) = self.child.kill() {
            eprintln!("[starfilesync-tray] 结束引擎子进程失败：{e}");
        }
        if let Ok(status) = self.child.wait() {
            eprintln!("[starfilesync-tray] 引擎已强制结束（{status}）");
        }
    }
}

/// 引擎日志超过这个大小时，下次拉起前改名为 `engine.old.log`（只留一份旧的）。
#[cfg(any(windows, test))]
const LOG_MAX: u64 = 10 << 20;

/// 以追加方式打开 `<data_dir>/engine.log`。
#[cfg(any(windows, test))]
fn open_log(data_dir: &Path) -> std::io::Result<std::fs::File> {
    std::fs::create_dir_all(data_dir)?;
    let path = data_dir.join("engine.log");
    if std::fs::metadata(&path).is_ok_and(|m| m.len() > LOG_MAX) {
        std::fs::rename(&path, data_dir.join("engine.old.log"))?;
    }
    std::fs::OpenOptions::new()
        .create(true)
        .append(true)
        .open(path)
}

/// 确保引擎可连：先探 `GET /api/info`；连不上且托盘旁边有引擎程序时拉起它，
/// 10 秒内每 0.5 秒重试，连上后重新读令牌（引擎首次启动才生成令牌）。
///
/// 返回托盘拉起的子进程（引擎本来就在跑时为 `None`）。
pub fn ensure_running(client: &Client, cfg: &TrayConfig) -> Result<Option<EngineProcess>, String> {
    if engine_reachable(client) {
        return Ok(None);
    }
    let Some(exe) = sibling_engine() else {
        return Err(format!(
            "连不上引擎 {}，且托盘旁边没有 starfilesync 可拉起",
            cfg.url
        ));
    };
    let port = url_port(&cfg.url).ok_or_else(|| format!("无法从 {} 解析端口", cfg.url))?;
    let mut proc = EngineProcess::spawn(&exe, port, &cfg.data_dir)
        .map_err(|e| format!("启动 {} 失败：{e}", exe.display()))?;
    let deadline = Instant::now() + Duration::from_secs(10);
    while Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(500));
        if engine_reachable(client) {
            client.reload_token();
            return Ok(Some(proc));
        }
        if let Some(code) = proc.exited() {
            return Err(format!("引擎 {} 启动后随即退出（{code}）", exe.display()));
        }
    }
    // 慢启动不算失败：子进程留着（退出时照样结束它），之后的轮询会继续连，
    // 遇到 401 也会重读令牌。
    eprintln!(
        "[starfilesync-tray] 已启动 {}，10 秒内尚未连上，继续在后台重试",
        exe.display()
    );
    Ok(Some(proc))
}

/// 引擎在不在：只要有 HTTP 应答就算在（401 是令牌问题，不是引擎没起来）。
fn engine_reachable(client: &Client) -> bool {
    !matches!(client.info(), Err(ApiError::Unreachable(_)))
}

#[cfg(windows)]
mod win_job {
    use std::os::windows::io::AsRawHandle;
    use std::process::Child;

    use windows_sys::Win32::Foundation::{CloseHandle, HANDLE};
    use windows_sys::Win32::System::JobObjects::{
        AssignProcessToJobObject, CreateJobObjectW, JobObjectExtendedLimitInformation,
        SetInformationJobObject, JOBOBJECT_EXTENDED_LIMIT_INFORMATION,
        JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE,
    };

    /// Job 句柄；关闭（drop 或托盘进程结束）时系统结束其中所有进程。
    pub struct Job(HANDLE);

    // HANDLE 是裸指针；Job 句柄本身可跨线程使用（引擎槽在线程间传递）。
    unsafe impl Send for Job {}

    impl Job {
        pub fn kill_on_close(child: &Child) -> std::io::Result<Self> {
            // SAFETY: 各调用的参数都是有效句柄 / 正确大小的已初始化结构体。
            unsafe {
                let h = CreateJobObjectW(std::ptr::null(), std::ptr::null());
                if h.is_null() {
                    return Err(std::io::Error::last_os_error());
                }
                let job = Job(h);
                let mut info: JOBOBJECT_EXTENDED_LIMIT_INFORMATION = std::mem::zeroed();
                info.BasicLimitInformation.LimitFlags = JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE;
                if SetInformationJobObject(
                    h,
                    JobObjectExtendedLimitInformation,
                    &info as *const _ as *const core::ffi::c_void,
                    std::mem::size_of::<JOBOBJECT_EXTENDED_LIMIT_INFORMATION>() as u32,
                ) == 0
                {
                    return Err(std::io::Error::last_os_error());
                }
                if AssignProcessToJobObject(h, child.as_raw_handle() as HANDLE) == 0 {
                    return Err(std::io::Error::last_os_error());
                }
                Ok(job)
            }
        }
    }

    impl Drop for Job {
        fn drop(&mut self) {
            // SAFETY: 句柄由 CreateJobObjectW 创建，只在这里关闭一次。
            unsafe {
                CloseHandle(self.0);
            }
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn dd() -> PathBuf {
        PathBuf::from("/默认/数据")
    }

    #[test]
    fn empty_config_uses_defaults() {
        let c = TrayConfig::parse("", dd()).unwrap();
        assert_eq!(c.url, DEFAULT_URL);
        assert_eq!(c.data_dir, dd());
    }

    #[test]
    fn config_overrides_url_and_data_dir() {
        let c = TrayConfig::parse(
            "url = \"http://127.0.0.1:9000\"\ndata_dir = \"/srv/starfilesync\"\n",
            dd(),
        )
        .unwrap();
        assert_eq!(c.url, "http://127.0.0.1:9000");
        assert_eq!(c.data_dir, PathBuf::from("/srv/starfilesync"));
    }

    #[test]
    fn config_trims_trailing_slash_of_url() {
        let c = TrayConfig::parse("url = \"http://127.0.0.1:9000/\"", dd()).unwrap();
        assert_eq!(c.url, "http://127.0.0.1:9000");
    }

    #[test]
    fn config_rejects_bad_toml_and_unknown_keys() {
        assert!(TrayConfig::parse("url = ", dd()).is_err());
        assert!(TrayConfig::parse("uri = \"x\"", dd()).is_err());
    }

    #[test]
    fn missing_config_file_uses_defaults() {
        let c = load_config(Some(Path::new("/不存在/tray.toml"))).unwrap();
        assert_eq!(c.url, DEFAULT_URL);
        assert_eq!(c.data_dir, default_data_dir());
    }

    #[test]
    fn config_file_is_read() {
        let dir =
            std::env::temp_dir().join(format!("starfilesync-tray-cfg-{}", std::process::id()));
        std::fs::create_dir_all(&dir).unwrap();
        let p = dir.join("tray.toml");
        std::fs::write(&p, "data_dir = \"/x\"").unwrap();
        let c = load_config(Some(&p)).unwrap();
        std::fs::remove_dir_all(&dir).unwrap();
        assert_eq!(c.data_dir, PathBuf::from("/x"));
        assert_eq!(c.url, DEFAULT_URL);
    }

    #[test]
    fn url_port_parsing() {
        assert_eq!(url_port("http://127.0.0.1:8730"), Some(8730));
        assert_eq!(url_port("http://localhost:9000/x"), Some(9000));
        assert_eq!(url_port("http://[::1]:8731"), Some(8731));
        assert_eq!(url_port("http://127.0.0.1"), Some(80));
        assert_eq!(url_port("https://example.com"), Some(443));
        assert_eq!(url_port("http://h:abc"), None);
        assert_eq!(url_port("ftp://h"), None);
    }

    #[test]
    fn log_is_appended_and_rotated() {
        use std::io::Write;
        let dir =
            std::env::temp_dir().join(format!("starfilesync-tray-log-{}", std::process::id()));
        let _ = std::fs::remove_dir_all(&dir);
        open_log(&dir).unwrap().write_all(b"one\n").unwrap();
        open_log(&dir).unwrap().write_all(b"two\n").unwrap();
        assert_eq!(
            std::fs::read(dir.join("engine.log")).unwrap(),
            b"one\ntwo\n"
        );
        // 轮换两次：第二次要能覆盖已有的 engine.old.log
        for text in [b"new\n", b"two\n"] {
            let f = std::fs::OpenOptions::new()
                .write(true)
                .open(dir.join("engine.log"))
                .unwrap();
            f.set_len(LOG_MAX + 1).unwrap();
            drop(f);
            open_log(&dir).unwrap().write_all(text).unwrap();
            assert_eq!(std::fs::read(dir.join("engine.log")).unwrap(), text);
            assert!(dir.join("engine.old.log").is_file());
        }
        let _ = std::fs::remove_dir_all(&dir);
    }
}
