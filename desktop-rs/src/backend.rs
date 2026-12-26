use serde_json::Value;
use std::fs;
use std::net::{SocketAddr, TcpStream};
use std::os::windows::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::thread;
use std::time::{Duration, Instant};

const CREATE_NO_WINDOW: u32 = 0x0800_0000;

pub fn project_dir() -> Result<PathBuf, String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    for dir in exe.ancestors().skip(1) {
        if dir.join("AutoBanVangRada12Core.exe").is_file() && dir.join("game").is_dir() {
            return Ok(dir.to_path_buf());
        }
    }
    Err("Không tìm thấy AutoBanVangRada12Core.exe và thư mục game cạnh ứng dụng".into())
}

fn web_port(root: &Path) -> u16 {
    let path = root.join("data").join("settings.json");
    fs::read_to_string(path)
        .ok()
        .and_then(|s| serde_json::from_str::<Value>(&s).ok())
        .and_then(|v| v["web_port"].as_u64())
        .and_then(|p| u16::try_from(p).ok())
        .filter(|p| *p > 0)
        .unwrap_or(20329)
}

fn port_open(port: u16) -> bool {
    let addr = SocketAddr::from(([127, 0, 0, 1], port));
    TcpStream::connect_timeout(&addr, Duration::from_millis(200)).is_ok()
}

pub fn api_request(base: &str, path: &str, body: Option<Value>) -> Result<Value, String> {
    request_with_timeout(base, path, body, Duration::from_secs(30))
}

fn request_with_timeout(
    base: &str,
    path: &str,
    body: Option<Value>,
    timeout: Duration,
) -> Result<Value, String> {
    let agent = ureq::AgentBuilder::new().timeout(timeout).build();
    let url = format!("{base}{path}");
    let response = match body {
        Some(body) => agent
            .post(&url)
            .set("Content-Type", "application/json")
            .send_string(&body.to_string()),
        None => agent.get(&url).call(),
    };
    let response = match response {
        Ok(response) => response,
        Err(ureq::Error::Status(code, response)) => {
            let body: Value = response
                .into_string()
                .ok()
                .and_then(|text| serde_json::from_str(&text).ok())
                .unwrap_or(Value::Null);
            return Err(body["error"]
                .as_str()
                .map(str::to_owned)
                .unwrap_or_else(|| format!("HTTP {code}")));
        }
        Err(error) => return Err(error.to_string()),
    };
    let text = response.into_string().map_err(|e| e.to_string())?;
    let data: Value = serde_json::from_str(&text).map_err(|e| e.to_string())?;
    if data["ok"] == false {
        return Err(data["error"].as_str().unwrap_or("Lỗi API").to_owned());
    }
    Ok(data)
}

pub struct Backend {
    pub base: String,
    child: Child,
}

impl Backend {
    pub fn start(root: &Path) -> Result<(Self, Value), String> {
        let port = web_port(root);
        if port_open(port) {
            return Err(
                "Cổng tool đang được sử dụng. Hãy đóng bản tool cũ trước khi mở giao diện Rust."
                    .into(),
            );
        }
        let exe = root.join("AutoBanVangRada12Core.exe");
        let child = Command::new(&exe)
            .arg("--backend")
            .current_dir(root)
            .creation_flags(CREATE_NO_WINDOW)
            .stdin(Stdio::null())
            .stdout(Stdio::null())
            .stderr(Stdio::null())
            .spawn()
            .map_err(|e| format!("Không mở được {}: {e}", exe.display()))?;
        let mut backend = Self {
            base: format!("http://127.0.0.1:{port}"),
            child,
        };
        let deadline = Instant::now() + Duration::from_secs(45);
        loop {
            if let Ok(state) = request_with_timeout(
                &backend.base,
                "/api/bootstrap",
                None,
                Duration::from_secs(2),
            ) {
                return Ok((backend, state));
            }
            if let Ok(Some(status)) = backend.child.try_wait() {
                return Err(format!("Go backend đã thoát khi khởi động: {status}"));
            }
            if Instant::now() >= deadline {
                return Err("Go backend khởi động quá 45 giây".into());
            }
            thread::sleep(Duration::from_millis(350));
        }
    }
}

impl Drop for Backend {
    fn drop(&mut self) {
        let _ = request_with_timeout(
            &self.base,
            "/api/app/quit",
            Some(serde_json::json!({})),
            Duration::from_secs(2),
        );
        for _ in 0..20 {
            if self.child.try_wait().ok().flatten().is_some() {
                return;
            }
            thread::sleep(Duration::from_millis(150));
        }
        let _ = self.child.kill();
        let _ = self.child.wait();
    }
}
