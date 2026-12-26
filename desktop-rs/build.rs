use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

fn watch_go_sources(root: &Path, nested: bool) {
    for entry in fs::read_dir(root).expect("Cannot read project directory") {
        let path = entry.expect("Cannot read project entry").path();
        if path.is_dir() {
            if nested || path.file_name().is_some_and(|name| name == "internal") {
                watch_go_sources(&path, true);
            }
        } else if path
            .extension()
            .is_some_and(|ext| ext == "go" || ext == "syso" || (nested && ext == "png"))
            || path
                .file_name()
                .is_some_and(|name| name == "go.mod" || name == "go.sum")
        {
            println!("cargo:rerun-if-changed={}", path.display());
        }
    }
}

fn go_executable() -> PathBuf {
    if let Some(path) = env::var_os("GO_EXE") {
        return path.into();
    }
    if let Some(profile) = env::var_os("USERPROFILE") {
        let sdk = PathBuf::from(profile).join("sdk/go1.20.14/bin/go.exe");
        if sdk.is_file() {
            return sdk;
        }
    }
    PathBuf::from("go")
}

fn main() {
    println!("cargo:rerun-if-env-changed=GO_EXE");
    let root = PathBuf::from(env::var_os("CARGO_MANIFEST_DIR").expect("Missing manifest dir"))
        .parent()
        .expect("Missing project root")
        .to_path_buf();
    watch_go_sources(&root, false);
    let output = PathBuf::from(env::var_os("OUT_DIR").expect("Missing Cargo output dir"))
        .join("AutoBanVangRada12Core.exe");
    let status = Command::new(go_executable())
        .current_dir(&root)
        .env("CGO_ENABLED", "0")
        .env("GOOS", "windows")
        .env("GOARCH", "amd64")
        .arg("build")
        .arg("-trimpath")
        .arg("-ldflags=-H windowsgui -s -w")
        .arg("-o")
        .arg(&output)
        .arg(".")
        .status()
        .expect("Cannot start Go compiler");
    assert!(status.success(), "Go backend build failed: {status}");
}
