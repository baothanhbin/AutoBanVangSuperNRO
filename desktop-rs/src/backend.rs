use serde_json::Value;
use std::fs;
use std::net::{SocketAddr, TcpStream};
use std::os::windows::process::CommandExt;
use std::path::{Path, PathBuf};
use std::process::{Child, Command, Stdio};
use std::thread;
use std::time::{Duration, Instant};

const CREATE_NO_WINDOW: u32 = 0x0800_0000;
const BACKEND_BYTES: &[u8] = include_bytes!(concat!(env!("OUT_DIR"), "/AutoBanVangRada12Core.exe"));

pub fn project_dir() -> Result<PathBuf, String> {
    let exe = std::env::current_exe().map_err(|e| e.to_string())?;
    for dir in exe.ancestors().skip(1) {
        if dir.join("game").is_dir() {
            return Ok(dir.to_path_buf());
        }
    }
    Err("Không tìm thấy thư mục game cạnh ứng dụng".into())
}

fn bundled_backend(root: &Path) -> Result<PathBuf, String> {
    let runtime = root.join("data").join("runtime");
    fs::create_dir_all(&runtime)
        .map_err(|error| format!("Không tạo được thư mục runtime: {error}"))?;
    let hash = BACKEND_BYTES
        .iter()
        .fold(0xcbf2_9ce4_8422_2325_u64, |hash, byte| {
            (hash ^ u64::from(*byte)).wrapping_mul(0x1000_0000_01b3)
        });
    let path = runtime.join(format!("AutoBanVangRada12Core-{hash:016x}.exe"));
    if fs::read(&path).is_ok_and(|bytes| bytes == BACKEND_BYTES) {
        return Ok(path);
    }
    fs::write(&path, BACKEND_BYTES)
        .map_err(|error| format!("Không giải nén được Go backend: {error}"))?;
    Ok(path)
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
    exe_path: PathBuf,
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
        let exe = bundled_backend(root)?;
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
            exe_path: exe,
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
                let _ = fs::remove_file(&self.exe_path);
                return;
            }
            thread::sleep(Duration::from_millis(150));
        }
        let _ = self.child.kill();
        let _ = self.child.wait();
        let _ = fs::remove_file(&self.exe_path);
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use std::net::TcpListener;
    use std::time::{SystemTime, UNIX_EPOCH};

    fn free_port() -> u16 {
        TcpListener::bind("127.0.0.1:0")
            .unwrap()
            .local_addr()
            .unwrap()
            .port()
    }

    #[test]
    fn bundled_backend_starts_without_a_separate_core_exe() {
        let stamp = SystemTime::now()
            .duration_since(UNIX_EPOCH)
            .unwrap()
            .as_nanos();
        let root =
            std::env::temp_dir().join(format!("rada-one-exe-{}-{stamp}", std::process::id()));
        fs::create_dir_all(root.join("game")).unwrap();
        fs::create_dir_all(root.join("data")).unwrap();
        let settings = serde_json::json!({
            "web_port": free_port(),
            "socket_port": free_port(),
            "target_item_ids": [281]
        });
        fs::write(root.join("data/settings.json"), settings.to_string()).unwrap();

        assert!(!root.join("AutoBanVangRada12Core.exe").exists());
        let (backend, snapshot) = Backend::start(&root).unwrap();
        assert!(snapshot["ok"] != false);
        let extracted = backend.exe_path.clone();
        assert!(extracted.is_file());
        drop(backend);
        assert!(!extracted.exists());
        fs::remove_dir_all(root).unwrap();
    }
}
