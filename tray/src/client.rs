//! 引擎 HTTP 客户端：本机令牌（`<dataDir>/local-token`）+ Bearer 认证。

use std::path::{Path, PathBuf};
use std::sync::{Arc, Mutex};
use std::time::Duration;

use serde::de::DeserializeOwned;
use serde::Deserialize;

use crate::state::{Snapshot, Status, Task};

/// 读令牌文件：去首尾空白；文件不存在或为空 → `None`。
pub fn read_token(path: &Path) -> Option<String> {
    match std::fs::read_to_string(path) {
        Ok(s) => {
            let t = s.trim();
            (!t.is_empty()).then(|| t.to_string())
        }
        Err(e) if e.kind() == std::io::ErrorKind::NotFound => None,
        Err(e) => {
            eprintln!(
                "[starfilesync-tray] 读取令牌文件 {} 失败：{e}",
                path.display()
            );
            None
        }
    }
}

/// 令牌文件路径。
pub fn token_path(data_dir: &Path) -> PathBuf {
    data_dir.join("local-token")
}

/// `GET /api/info`。
#[derive(Debug, Clone, Deserialize)]
#[serde(rename_all = "camelCase")]
pub struct Info {
    pub version: String,
    pub node_name: String,
    pub data_dir: String,
}

#[derive(Deserialize)]
struct Paused {
    paused: bool,
}

#[derive(Deserialize)]
struct RunAll {
    count: u64,
}

/// 请求失败的类别：连不上、令牌不被接受、其它（非 2xx / 响应解析失败）。
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum ApiError {
    Unreachable(String),
    Unauthorized,
    Failed(String),
}

impl std::fmt::Display for ApiError {
    fn fmt(&self, f: &mut std::fmt::Formatter<'_>) -> std::fmt::Result {
        match self {
            ApiError::Unreachable(m) | ApiError::Failed(m) => f.write_str(m),
            ApiError::Unauthorized => f.write_str("本机令牌未被引擎接受（401）"),
        }
    }
}

/// 引擎客户端。可 Clone 到后台线程；令牌各副本共享，任一处重读后都生效。
#[derive(Clone)]
pub struct Client {
    base: String,
    token_file: PathBuf,
    token: Arc<Mutex<Option<String>>>,
    agent: ureq::Agent,
}

impl Client {
    pub fn new(base_url: &str, data_dir: &Path) -> Self {
        let token_file = token_path(data_dir);
        let token = read_token(&token_file);
        Self {
            base: base_url.trim_end_matches('/').to_string(),
            token_file,
            token: Arc::new(Mutex::new(token)),
            agent: ureq::AgentBuilder::new()
                .timeout(Duration::from_secs(3))
                .build(),
        }
    }

    pub fn has_token(&self) -> bool {
        self.token
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .is_some()
    }

    /// 重读令牌文件（引擎首次启动才生成令牌；401 时也重读一次）。
    pub fn reload_token(&self) {
        let t = read_token(&self.token_file);
        *self.token.lock().unwrap_or_else(|e| e.into_inner()) = t;
    }

    fn request(&self, method: &str, path: &str) -> ureq::Request {
        let req = self.agent.request(method, &format!("{}{path}", self.base));
        match self
            .token
            .lock()
            .unwrap_or_else(|e| e.into_inner())
            .as_deref()
        {
            Some(t) => req.set("Authorization", &format!("Bearer {t}")),
            None => req,
        }
    }

    /// 发请求并解析 JSON；401 时重读令牌再试一次。
    fn call<T: DeserializeOwned>(
        &self,
        method: &str,
        path: &str,
        body: Option<&serde_json::Value>,
    ) -> Result<T, ApiError> {
        // 错误装箱：ureq::Error 体积大（clippy::result_large_err）。
        let send = || {
            let req = self.request(method, path);
            match body {
                Some(b) => req.send_json(b),
                None => req.call(),
            }
            .map_err(Box::new)
        };
        let resp = match send() {
            Err(e) if matches!(*e, ureq::Error::Status(401, _)) => {
                self.reload_token();
                send()
            }
            other => other,
        };
        let resp = resp.map_err(|e| match *e {
            ureq::Error::Status(401, _) => ApiError::Unauthorized,
            ureq::Error::Status(code, r) => {
                let msg = r.into_string().unwrap_or_default();
                ApiError::Failed(format!("{method} {path} → {code} {}", msg.trim()))
            }
            ureq::Error::Transport(t) => {
                ApiError::Unreachable(format!("{method} {path} 连接失败：{t}"))
            }
        })?;
        resp.into_json::<T>()
            .map_err(|e| ApiError::Failed(format!("{method} {path} 响应解析失败：{e}")))
    }

    pub fn info(&self) -> Result<Info, ApiError> {
        self.call("GET", "/api/info", None)
    }

    /// 拉一轮快照：任务、状态、暂停。
    pub fn snapshot(&self) -> Result<Snapshot, ApiError> {
        let tasks: Vec<Task> = self.call("GET", "/api/tasks", None)?;
        let statuses: Vec<Status> = self.call("GET", "/api/status", None)?;
        let paused: Paused = self.call("GET", "/api/pause", None)?;
        Ok(Snapshot {
            tasks,
            statuses,
            paused: paused.paused,
        })
    }

    pub fn set_paused(&self, paused: bool) -> Result<bool, ApiError> {
        let body = serde_json::json!({ "paused": paused });
        let r: Paused = self.call("PUT", "/api/pause", Some(&body))?;
        Ok(r.paused)
    }

    /// 立即运行全部已启用任务，返回触发的任务数。
    pub fn run_all(&self) -> Result<u64, ApiError> {
        let r: RunAll = self.call("POST", "/api/tasks/run-all", None)?;
        Ok(r.count)
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn tmp(name: &str) -> PathBuf {
        let dir = std::env::temp_dir().join(format!(
            "starfilesync-tray-tok-{}-{name}",
            std::process::id()
        ));
        std::fs::create_dir_all(&dir).unwrap();
        dir
    }

    #[test]
    fn token_is_trimmed() {
        let dir = tmp("trim");
        std::fs::write(token_path(&dir), "  abc123\n").unwrap();
        assert_eq!(read_token(&token_path(&dir)).as_deref(), Some("abc123"));
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn missing_token_is_none() {
        let dir = tmp("missing");
        assert_eq!(read_token(&token_path(&dir)), None);
        std::fs::remove_dir_all(&dir).unwrap();
    }

    /// 起一个只应答一次的 HTTP 服务，返回地址与收到的请求原文。
    fn one_shot_server(response: &'static str) -> (String, std::sync::mpsc::Receiver<String>) {
        use std::io::{Read, Write};
        let l = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = format!("http://{}", l.local_addr().unwrap());
        let (tx, rx) = std::sync::mpsc::channel();
        std::thread::spawn(move || {
            let (mut s, _) = l.accept().unwrap();
            // 请求头与正文可能分两次到达；没读完就关连接，Windows 会直接重置它。
            let mut req = Vec::new();
            let mut buf = [0u8; 8192];
            loop {
                let n = s.read(&mut buf).unwrap();
                req.extend_from_slice(&buf[..n]);
                let text = String::from_utf8_lossy(&req).to_ascii_lowercase();
                let done = text.split_once("\r\n\r\n").is_some_and(|(head, body)| {
                    let want = head
                        .lines()
                        .find_map(|l| l.strip_prefix("content-length:"))
                        .map_or(0, |v| v.trim().parse().unwrap());
                    body.len() >= want
                });
                if n == 0 || done {
                    break;
                }
            }
            tx.send(String::from_utf8_lossy(&req).into_owned()).unwrap();
            s.write_all(response.as_bytes()).unwrap();
        });
        (addr, rx)
    }

    #[test]
    fn requests_carry_bearer_token() {
        let dir = tmp("bearer");
        std::fs::write(token_path(&dir), "tok42\n").unwrap();
        let (addr, rx) = one_shot_server(
            "HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 15\r\nConnection: close\r\n\r\n{\"paused\":true}",
        );
        let c = Client::new(&addr, &dir);
        assert_eq!(c.set_paused(true), Ok(true));
        let req = rx.recv().unwrap();
        assert!(req.starts_with("PUT /api/pause "), "{req}");
        assert!(
            req.to_ascii_lowercase()
                .contains("authorization: bearer tok42\r\n"),
            "{req}"
        );
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn unauthorized_is_distinguished() {
        let dir = tmp("401");
        // 两次请求都 401（首次 + 重读令牌后的重试）：起两个一次性应答不方便，
        // 这里用一个能应答两次的服务。
        let l = std::net::TcpListener::bind("127.0.0.1:0").unwrap();
        let addr = format!("http://{}", l.local_addr().unwrap());
        std::thread::spawn(move || {
            use std::io::{Read, Write};
            for _ in 0..2 {
                let (mut s, _) = l.accept().unwrap();
                let mut buf = vec![0u8; 8192];
                let _ = s.read(&mut buf).unwrap();
                s.write_all(
                    b"HTTP/1.1 401 Unauthorized\r\nContent-Length: 0\r\nConnection: close\r\n\r\n",
                )
                .unwrap();
            }
        });
        let c = Client::new(&addr, &dir);
        assert_eq!(c.info().unwrap_err(), ApiError::Unauthorized);
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn connection_failure_is_an_error() {
        let dir = tmp("refused");
        // 绑定后立刻释放，得到一个大概率无人监听的端口。
        let port = std::net::TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap()
            .port();
        let c = Client::new(&format!("http://127.0.0.1:{port}"), &dir);
        assert!(matches!(c.info(), Err(ApiError::Unreachable(_))));
        std::fs::remove_dir_all(&dir).unwrap();
    }

    #[test]
    fn blank_token_is_none() {
        let dir = tmp("blank");
        std::fs::write(token_path(&dir), " \n").unwrap();
        assert_eq!(read_token(&token_path(&dir)), None);
        std::fs::remove_dir_all(&dir).unwrap();
    }
}
