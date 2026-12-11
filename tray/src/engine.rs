//! 托盘配置读取，以及拉起 / 停止引擎子进程。

use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::time::{Duration, Instant};

use serde::Deserialize;

use crate::client::Client;

pub const DEFAULT_URL: &str = "http://127.0.0.1:8730";

/// `<配置目录>/wind-filesync/tray.toml` 的内容，缺省字段取默认值。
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

/// 配置文件路径：`WFS_TRAY_CONFIG` 环境变量优先，否则 `<配置目录>/wind-filesync/tray.toml`。
pub fn config_path() -> Option<PathBuf> {
    if let Some(p) = std::env::var_os("WFS_TRAY_CONFIG") {
        return Some(PathBuf::from(p));
    }
    dirs::config_dir().map(|d| d.join("wind-filesync").join("tray.toml"))
}

/// 引擎的默认数据目录，与 `internal/config` 一致：`<用户配置目录>/wind-filesync`。
pub fn default_data_dir() -> PathBuf {
    dirs::config_dir()
        .map(|d| d.join("wind-filesync"))
        .unwrap_or_else(|| PathBuf::from("wind-filesync"))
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

/// 托盘可执行文件旁边的引擎程序（`wfs` / `wfs.exe`）。
pub fn sibling_engine() -> Option<PathBuf> {
    let exe = std::env::current_exe().ok()?;
    let name = if cfg!(windows) { "wfs.exe" } else { "wfs" };
    let p = exe.parent()?.join(name);
    p.is_file().then_some(p)
}

/// 托盘自己拉起的引擎子进程。外部启动的引擎不会有这个值，托盘也就不会去动它。
pub struct EngineProcess {
    child: Child,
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
        #[cfg(windows)]
        {
            use std::os::windows::process::CommandExt;
            const CREATE_NO_WINDOW: u32 = 0x0800_0000;
            cmd.creation_flags(CREATE_NO_WINDOW);
        }
        Ok(Self {
            child: cmd.spawn()?,
        })
    }

    /// 子进程已退出时返回其退出状态。
    fn exited(&mut self) -> Option<std::process::ExitStatus> {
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
                    if let Ok(Some(_)) = self.child.try_wait() {
                        return;
                    }
                    std::thread::sleep(Duration::from_millis(100));
                }
            }
        }
        if let Err(e) = self.child.kill() {
            eprintln!("[wfs-tray] 结束引擎子进程失败：{e}");
        }
        let _ = self.child.wait();
    }
}

/// 确保引擎可连：先探 `GET /api/info`；连不上且托盘旁边有引擎程序时拉起它，
/// 10 秒内每 0.5 秒重试，连上后重新读令牌（引擎首次启动才生成令牌）。
///
/// 返回托盘拉起的子进程（引擎本来就在跑时为 `None`）。
pub fn ensure_running(client: &Client, cfg: &TrayConfig) -> Result<Option<EngineProcess>, String> {
    if client.info().is_ok() {
        return Ok(None);
    }
    let Some(exe) = sibling_engine() else {
        return Err(format!("连不上引擎 {}，且托盘旁边没有 wfs 可拉起", cfg.url));
    };
    let port = url_port(&cfg.url).ok_or_else(|| format!("无法从 {} 解析端口", cfg.url))?;
    let mut proc = EngineProcess::spawn(&exe, port, &cfg.data_dir)
        .map_err(|e| format!("启动 {} 失败：{e}", exe.display()))?;
    let deadline = Instant::now() + Duration::from_secs(10);
    while Instant::now() < deadline {
        std::thread::sleep(Duration::from_millis(500));
        if client.info().is_ok() {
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
        "[wfs-tray] 已启动 {}，10 秒内尚未连上，继续在后台重试",
        exe.display()
    );
    Ok(Some(proc))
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
            "url = \"http://127.0.0.1:9000\"\ndata_dir = \"/srv/wfs\"\n",
            dd(),
        )
        .unwrap();
        assert_eq!(c.url, "http://127.0.0.1:9000");
        assert_eq!(c.data_dir, PathBuf::from("/srv/wfs"));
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
        let dir = std::env::temp_dir().join(format!("wfs-tray-cfg-{}", std::process::id()));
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
}
