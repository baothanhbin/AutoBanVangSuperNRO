#![windows_subsystem = "windows"]

mod backend;
mod ui;

use eframe::egui;

#[link(name = "user32")]
unsafe extern "system" {
    fn MessageBoxW(hwnd: isize, text: *const u16, caption: *const u16, flags: u32) -> i32;
}

fn show_error(message: &str) {
    let text: Vec<u16> = message.encode_utf16().chain(std::iter::once(0)).collect();
    let caption: Vec<u16> = "Giao dịch vật phẩm\0".encode_utf16().collect();
    unsafe { MessageBoxW(0, text.as_ptr(), caption.as_ptr(), 0x10) };
}

fn run() -> Result<(), String> {
    let root = backend::project_dir()?;
    let (backend, initial) = backend::Backend::start(&root)?;
    let base = backend.base.clone();
    let options = eframe::NativeOptions {
        viewport: egui::ViewportBuilder::default()
            .with_inner_size([1180.0, 680.0])
            .with_min_inner_size([860.0, 560.0])
            .with_position([64.0, 24.0]),
        renderer: eframe::Renderer::Glow,
        persist_window: false,
        ..Default::default()
    };
    let result = eframe::run_native(
        "Giao dịch vật phẩm",
        options,
        Box::new(move |cc| Ok(Box::new(ui::UiApp::new(cc, base, initial)))),
    );
    drop(backend);
    result.map_err(|e| e.to_string())
}

fn main() {
    if let Err(error) = run() {
        show_error(&error);
    }
}
