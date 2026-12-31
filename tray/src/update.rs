//! 检查更新：查 GitHub 最新发布；安装交给官方安装脚本（它会校验、替换并重启托盘）。仅 Windows。

use std::path::Path;
use std::time::Duration;

pub const VERSION: &str = env!("STARFILESYNC_VERSION");

const LATEST: &str = "https://api.github.com/repos/huanfeng/StarFileSync/releases/latest";
const INSTALLER: &str =
    "https://raw.githubusercontent.com/huanfeng/StarFileSync/main/scripts/install.ps1";

/// 查最新版本；比当前新时返回它的版本号。
pub fn check() -> Result<Option<String>, String> {
    #[derive(serde::Deserialize)]
    struct Release {
        tag_name: String,
    }
    let r: Release = ureq::AgentBuilder::new()
        .timeout(Duration::from_secs(20))
        .build()
        .get(LATEST)
        .set("User-Agent", "starfilesync-tray")
        .call()
        .map_err(|e| format!("无法访问 GitHub：{e}"))?
        .into_json()
        .map_err(|e| format!("响应解析失败：{e}"))?;
    let latest = r.tag_name.trim_start_matches('v');
    Ok(newer(latest, VERSION).then(|| latest.to_string()))
}

/// `a` 是否比 `b` 新；任一不是 `x.y.z` 时视为否。
fn newer(a: &str, b: &str) -> bool {
    let parse = |v: &str| -> Option<[u32; 3]> {
        let mut it = v.split('.').map(|p| p.parse().ok());
        let r = [it.next()??, it.next()??, it.next()??];
        it.next().is_none().then_some(r)
    };
    matches!((parse(a), parse(b)), (Some(a), Some(b)) if a > b)
}

/// 由 scoop 安装的程序交给 scoop 更新，否则它的版本记录会错乱。
pub fn is_scoop(exe: &Path) -> bool {
    exe.to_string_lossy()
        .replace('\\', "/")
        .to_ascii_lowercase()
        .contains("/scoop/apps/")
}

/// 打开一个 PowerShell 窗口运行安装脚本，更新当前所在目录。
pub fn install(exe: &Path) -> std::io::Result<()> {
    let dir = exe.parent().unwrap_or(exe);
    std::process::Command::new("powershell")
        .args(["-NoProfile", "-ExecutionPolicy", "Bypass", "-Command"])
        .arg(format!(
            "try {{ irm {INSTALLER} | iex }} catch {{ Write-Host $_ -ForegroundColor Red; Read-Host '更新失败，按回车关闭' }}"
        ))
        .env("STARFILESYNC_DIR", dir)
        .spawn()
        .map(|_| ())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn compares_versions() {
        assert!(newer("0.2.0", "0.1.9"));
        assert!(newer("0.10.0", "0.9.0"));
        assert!(!newer("0.1.0", "0.1.0"));
        assert!(!newer("0.1.0", "0.2.0"));
        assert!(!newer("1.0.0-rc1", "0.2.0"));
        assert!(!newer("", "0.2.0"));
    }

    #[test]
    fn detects_scoop() {
        assert!(is_scoop(Path::new(
            r"C:\Users\a\scoop\apps\starfilesync\current\starfilesync-tray.exe"
        )));
        assert!(!is_scoop(Path::new(
            r"C:\Users\a\AppData\Local\Programs\StarFileSync\starfilesync-tray.exe"
        )));
    }
}
