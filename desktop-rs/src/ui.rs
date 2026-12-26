use crate::backend::api_request;
use chrono::{DateTime, Local, Utc};
use eframe::egui::{self, Color32, RichText};
use serde_json::{Value, json};
use std::fs;
use std::sync::mpsc::{self, Receiver, Sender};
use std::thread;
use std::time::{Duration, Instant};

const INK: Color32 = Color32::from_rgb(31, 42, 59);
const MUTED: Color32 = Color32::from_rgb(111, 125, 142);
const ACCENT: Color32 = Color32::from_rgb(195, 91, 39);
const BORDER: Color32 = Color32::from_rgb(224, 231, 239);
const SURFACE: Color32 = Color32::WHITE;

#[derive(Clone, Copy, PartialEq, Eq)]
enum Page {
    Control,
    History,
}

fn svg_texture(ctx: &egui::Context, name: &str, source: &str) -> Option<egui::TextureHandle> {
    let tree = resvg::usvg::Tree::from_str(source, &resvg::usvg::Options::default()).ok()?;
    let mut pixmap = resvg::tiny_skia::Pixmap::new(128, 128)?;
    let scale = 128.0 / tree.size().width().max(tree.size().height());
    resvg::render(
        &tree,
        resvg::tiny_skia::Transform::from_scale(scale, scale),
        &mut pixmap.as_mut(),
    );
    let image = egui::ColorImage::from_rgba_unmultiplied([128, 128], pixmap.data());
    Some(ctx.load_texture(name, image, egui::TextureOptions::LINEAR))
}

fn card() -> egui::Frame {
    egui::Frame::new()
        .fill(SURFACE)
        .stroke(egui::Stroke::new(1.0, BORDER))
        .corner_radius(egui::CornerRadius::same(12))
        .inner_margin(egui::Margin::same(16))
}

fn primary_button(label: &str) -> egui::Button<'_> {
    egui::Button::new(RichText::new(label).color(Color32::WHITE).strong())
        .fill(ACCENT)
        .stroke(egui::Stroke::NONE)
        .corner_radius(egui::CornerRadius::same(7))
        .min_size(egui::vec2(112.0, 30.0))
}

#[derive(Default)]
struct Forms {
    item_id: String,
    qty: String,
    map_id: String,
    zone_id: String,
    partner: String,
    goal: String,
    username: String,
    password: String,
    bulk_users: String,
    bulk_password: String,
    server: String,
    search: String,
}

#[derive(Clone, Copy)]
enum ActionKind {
    Generic,
    SaveSettings,
    AddAccount,
    AddBulk,
}

#[derive(Clone)]
struct PendingAction {
    question: String,
    path: &'static str,
    body: Value,
    success: String,
}

enum UiEvent {
    Snapshot(Result<Value, String>),
    ActionDone(Result<Value, String>, String, ActionKind),
}

pub struct UiApp {
    base: String,
    state: Value,
    tx: Sender<UiEvent>,
    rx: Receiver<UiEvent>,
    forms: Forms,
    settings_dirty: bool,
    bulk_mode: bool,
    add_form_open: bool,
    page: Page,
    scroll_to_top: bool,
    orb_icon: Option<egui::TextureHandle>,
    radar_icon: Option<egui::TextureHandle>,
    ledger_icon: Option<egui::TextureHandle>,
    account_filter: usize,
    notice: String,
    notice_error: bool,
    pending: Option<PendingAction>,
    busy: bool,
    polling: bool,
    last_poll: Instant,
}

fn text(value: &Value, key: &str) -> String {
    value[key].as_str().unwrap_or_default().to_owned()
}

fn number(value: &Value, key: &str) -> i64 {
    value[key].as_i64().unwrap_or_default()
}

fn flag(value: &Value, key: &str) -> bool {
    value[key].as_bool().unwrap_or(false)
}

fn rada_qty(items: &Value) -> i64 {
    items
        .as_array()
        .and_then(|items| items.iter().find(|item| number(item, "item_id") == 281))
        .map(|item| number(item, "qty"))
        .unwrap_or_default()
}

fn has_id_281(ids: &Value) -> bool {
    ids.as_array()
        .is_some_and(|ids| ids.iter().any(|id| id.as_i64() == Some(281)))
}

fn only_id_281(ids: &Value) -> bool {
    ids.as_array()
        .is_some_and(|ids| ids.len() == 1 && ids[0].as_i64() == Some(281))
}

fn timestamp(ms: i64) -> String {
    DateTime::<Utc>::from_timestamp_millis(ms)
        .map(|value| {
            value
                .with_timezone(&Local)
                .format("%d/%m/%Y %H:%M:%S")
                .to_string()
        })
        .unwrap_or_else(|| "—".into())
}

fn small_label(ui: &mut egui::Ui, label: impl Into<String>) {
    ui.label(RichText::new(label.into()).size(12.0).color(MUTED));
}

fn field(ui: &mut egui::Ui, label: &str, value: &mut String) -> bool {
    small_label(ui, label);
    ui.add_sized(
        [ui.available_width(), 29.0],
        egui::TextEdit::singleline(value).frame(
            egui::Frame::new()
                .fill(SURFACE)
                .stroke(egui::Stroke::new(1.0, BORDER))
                .corner_radius(egui::CornerRadius::same(6))
                .inner_margin(egui::Margin::symmetric(9, 5)),
        ),
    )
    .changed()
}

impl UiApp {
    pub fn new(cc: &eframe::CreationContext<'_>, base: String, initial: Value) -> Self {
        let mut visuals = egui::Visuals::light();
        visuals.panel_fill = Color32::from_rgb(246, 248, 251);
        visuals.window_fill = SURFACE;
        visuals.extreme_bg_color = SURFACE;
        visuals.widgets.inactive.bg_fill = Color32::from_rgb(249, 250, 252);
        visuals.widgets.inactive.bg_stroke = egui::Stroke::new(1.0, BORDER);
        visuals.widgets.active.bg_stroke = egui::Stroke::new(1.0, ACCENT);
        visuals.widgets.hovered.bg_fill = Color32::from_rgb(255, 243, 232);
        visuals.widgets.hovered.bg_stroke = egui::Stroke::new(1.0, ACCENT);
        visuals.faint_bg_color = Color32::from_rgb(246, 248, 251);
        visuals.selection.bg_fill = Color32::from_rgb(246, 194, 146);
        cc.egui_ctx.set_visuals(visuals);
        if let Ok(bytes) = fs::read("C:\\Windows\\Fonts\\segoeui.ttf") {
            let mut fonts = egui::FontDefinitions::default();
            fonts
                .font_data
                .insert("Segoe UI".into(), egui::FontData::from_owned(bytes).into());
            fonts
                .families
                .entry(egui::FontFamily::Proportional)
                .or_default()
                .insert(0, "Segoe UI".into());
            cc.egui_ctx.set_fonts(fonts);
        }
        let mut style = (*cc.egui_ctx.style_of(egui::Theme::Light)).clone();
        style.spacing.item_spacing = egui::vec2(9.0, 7.0);
        style.spacing.button_padding = egui::vec2(10.0, 6.0);
        style.spacing.scroll = egui::style::ScrollStyle::solid();
        style
            .text_styles
            .insert(egui::TextStyle::Body, egui::FontId::proportional(14.0));
        style
            .text_styles
            .insert(egui::TextStyle::Button, egui::FontId::proportional(14.0));
        style
            .text_styles
            .insert(egui::TextStyle::Heading, egui::FontId::proportional(20.0));
        cc.egui_ctx.set_global_style(style);
        let orb_icon = svg_texture(&cc.egui_ctx, "orb", include_str!("../assets/orb.svg"));
        let radar_icon = svg_texture(&cc.egui_ctx, "radar", include_str!("../assets/radar.svg"));
        let ledger_icon = svg_texture(&cc.egui_ctx, "ledger", include_str!("../assets/ledger.svg"));
        let (tx, rx) = mpsc::channel();
        let mut app = Self {
            base,
            state: Value::Null,
            tx,
            rx,
            forms: Forms::default(),
            settings_dirty: false,
            bulk_mode: false,
            add_form_open: false,
            page: Page::Control,
            scroll_to_top: false,
            orb_icon,
            radar_icon,
            ledger_icon,
            account_filter: 0,
            notice: String::new(),
            notice_error: false,
            pending: None,
            busy: false,
            polling: false,
            last_poll: Instant::now(),
        };
        app.apply_snapshot(initial);
        app
    }

    fn apply_snapshot(&mut self, state: Value) {
        if !self.settings_dirty {
            let settings = &state["settings"];
            self.forms.item_id = settings["target_item_ids"][0]
                .as_i64()
                .unwrap_or(281)
                .to_string();
            self.forms.qty = number(settings, "rada_per_trade").max(1).to_string();
            self.forms.map_id = number(settings, "meet_map_id").to_string();
            self.forms.zone_id = number(settings, "meet_zone_id").to_string();
            self.forms.partner = text(settings, "partner_name");
            self.forms.goal = number(settings, "rada_trade_goal").to_string();
        }
        if self.forms.server.is_empty()
            && let Some(first) = state["servers"]
                .as_array()
                .and_then(|servers| servers.first())
        {
            self.forms.server = text(first, "id");
        }
        self.state = state;
    }

    fn refresh(&mut self, ctx: &egui::Context) {
        if self.polling || self.busy {
            return;
        }
        self.polling = true;
        self.last_poll = Instant::now();
        let base = self.base.clone();
        let tx = self.tx.clone();
        let ctx = ctx.clone();
        thread::spawn(move || {
            let _ = tx.send(UiEvent::Snapshot(api_request(
                &base,
                "/api/bootstrap",
                None,
            )));
            ctx.request_repaint();
        });
    }

    fn dispatch(
        &mut self,
        ctx: &egui::Context,
        path: &'static str,
        body: Value,
        success: impl Into<String>,
        kind: ActionKind,
    ) {
        if self.busy {
            return;
        }
        self.busy = true;
        let base = self.base.clone();
        let tx = self.tx.clone();
        let ctx = ctx.clone();
        let success = success.into();
        thread::spawn(move || {
            let result = api_request(&base, path, Some(body))
                .and_then(|_| api_request(&base, "/api/bootstrap", None));
            let _ = tx.send(UiEvent::ActionDone(result, success, kind));
            ctx.request_repaint();
        });
    }

    fn read_events(&mut self) {
        while let Ok(event) = self.rx.try_recv() {
            match event {
                UiEvent::Snapshot(result) => {
                    self.polling = false;
                    if let Ok(state) = result {
                        self.apply_snapshot(state);
                    }
                }
                UiEvent::ActionDone(result, success, kind) => {
                    self.busy = false;
                    match result {
                        Ok(state) => {
                            match kind {
                                ActionKind::SaveSettings => self.settings_dirty = false,
                                ActionKind::AddAccount => {
                                    self.forms.username.clear();
                                    self.forms.password.clear();
                                }
                                ActionKind::AddBulk => {
                                    self.forms.bulk_users.clear();
                                    self.forms.bulk_password.clear();
                                }
                                ActionKind::Generic => {}
                            }
                            self.apply_snapshot(state);
                            self.notice = success;
                            self.notice_error = false;
                        }
                        Err(error) => {
                            self.notice = error;
                            self.notice_error = true;
                        }
                    }
                }
            }
        }
    }

    fn error(&mut self, message: impl Into<String>) {
        self.notice = message.into();
        self.notice_error = true;
    }

    fn confirm(
        &mut self,
        question: impl Into<String>,
        path: &'static str,
        body: Value,
        success: impl Into<String>,
    ) {
        self.pending = Some(PendingAction {
            question: question.into(),
            path,
            body,
            success: success.into(),
        });
    }

    fn top_bar(&mut self, ui: &mut egui::Ui) {
        egui::Frame::new()
            .fill(INK)
            .inner_margin(egui::Margin::symmetric(20, 13))
            .show(ui, |ui| {
                ui.horizontal(|ui| {
                    if let Some(icon) = &self.orb_icon {
                        ui.add(egui::Image::new(icon).fit_to_exact_size(egui::vec2(38.0, 38.0)));
                    }
                    ui.vertical(|ui| {
                        ui.label(
                            RichText::new("RADA 12")
                                .size(18.0)
                                .strong()
                                .color(Color32::WHITE),
                        );
                        ui.label(
                            RichText::new("Điều khiển giao dịch")
                                .size(11.0)
                                .color(Color32::from_rgb(181, 194, 210)),
                        );
                    });
                    ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                        let status = if self.busy {
                            "Đang xử lý...".to_owned()
                        } else {
                            text(&self.state, "sheet_status")
                        };
                        ui.label(
                            RichText::new(status)
                                .size(11.0)
                                .color(Color32::from_rgb(205, 222, 213)),
                        );
                    });
                });
            });
        ui.add_space(10.0);
        ui.horizontal(|ui| {
            let control = self.page == Page::Control;
            let history = self.page == Page::History;
            if ui.selectable_label(control, "  Điều khiển  ").clicked() {
                self.page = Page::Control;
                self.scroll_to_top = true;
            }
            if ui
                .selectable_label(history, "  Lịch sử giao dịch  ")
                .clicked()
            {
                self.page = Page::History;
                self.scroll_to_top = true;
            }
        });
        ui.separator();
    }

    fn overview(&mut self, ui: &mut egui::Ui) {
        let rows = self.state["rows"].as_array().cloned().unwrap_or_default();
        let senders: Vec<&Value> = rows
            .iter()
            .filter(|row| row["account"]["role"] == "sender")
            .collect();
        let running = senders
            .iter()
            .filter(|row| flag(&row["runtime"], "running"))
            .count();
        let target_281 = has_id_281(&self.state["settings"]["target_item_ids"]);
        let synced: i64 = senders
            .iter()
            .map(|row| {
                let account = &row["account"];
                let runtime = &row["runtime"];
                let live = flag(runtime, "running") && flag(runtime, "connected") && target_281;
                if live {
                    rada_qty(&runtime["matched_items"])
                } else if number(account, "last_inventory_sync") > 0
                    && has_id_281(&account["last_inventory_target_ids"])
                {
                    rada_qty(&account["matched_items"])
                } else {
                    0
                }
            })
            .sum();
        let traded = number(&self.state, "rada_traded");
        let goal = number(&self.state["settings"], "rada_trade_goal");
        ui.columns(4, |cols| {
            for (index, (column, (label, value))) in cols
                .iter_mut()
                .zip([
                    ("Tài khoản gửi", senders.len().to_string()),
                    ("Đang chạy", running.to_string()),
                    ("Rada đã đồng bộ", synced.to_string()),
                    ("Đã giao dịch ID 281", traded.to_string()),
                ])
                .enumerate()
            {
                card().show(column, |ui| {
                    ui.set_min_height(69.0);
                    ui.horizontal(|ui| {
                        small_label(ui, label);
                        let icon = match index {
                            2 => self.radar_icon.as_ref(),
                            3 => self.ledger_icon.as_ref(),
                            _ => None,
                        };
                        if let Some(icon) = icon {
                            ui.add(
                                egui::Image::new(icon).fit_to_exact_size(egui::vec2(16.0, 16.0)),
                            );
                        }
                    });
                    ui.label(
                        RichText::new(value)
                            .size(24.0)
                            .strong()
                            .color(if index == 3 { ACCENT } else { INK }),
                    );
                });
            }
        });
        ui.horizontal(|ui| {
            if goal > 0 {
                ui.label(format!("Mục tiêu: {traded}/{goal}"));
                if traded >= goal {
                    ui.colored_label(Color32::from_rgb(143, 91, 32), "Đã đạt mục tiêu");
                }
            } else {
                small_label(ui, "Chưa đặt mục tiêu tổng");
            }
            if ui
                .add_enabled(!self.busy, egui::Button::new("Reset bộ đếm"))
                .clicked()
            {
                self.confirm(
                    "Reset số rada đã giao dịch về 0? Lịch sử vẫn được giữ lại.",
                    "/api/rada/reset",
                    json!({}),
                    "Đã reset bộ đếm rada.",
                );
            }
        });
    }

    fn save_settings(&mut self, ctx: &egui::Context) {
        let parse = |raw: &str, min: i64, max: i64| {
            raw.trim()
                .parse::<i64>()
                .ok()
                .filter(|n| *n >= min && *n <= max)
        };
        let Some(item_id) = parse(&self.forms.item_id, 0, 32767) else {
            self.error("ID vật phẩm phải từ 0 đến 32767.");
            return;
        };
        let Some(qty) = parse(&self.forms.qty, 1, 2_147_483_647) else {
            self.error("Số lượng mỗi lượt phải lớn hơn 0.");
            return;
        };
        let Some(map_id) = parse(&self.forms.map_id, 0, 255) else {
            self.error("Map phải từ 0 đến 255.");
            return;
        };
        let Some(zone_id) = parse(&self.forms.zone_id, 0, 99) else {
            self.error("Khu phải từ 0 đến 99.");
            return;
        };
        let Some(goal) = parse(&self.forms.goal, 0, 1_000_000_000) else {
            self.error("Mục tiêu tổng phải từ 0 đến 1 tỷ.");
            return;
        };
        let partner = self.forms.partner.trim();
        if partner.is_empty() || partner.chars().count() > 80 {
            self.error("Nhập tên nhân vật người nhận (tối đa 80 ký tự).");
            return;
        }
        let mut settings = self.state["settings"].clone();
        settings["target_item_ids"] = json!([item_id]);
        settings["rada_per_trade"] = json!(qty);
        settings["meet_map_id"] = json!(map_id);
        settings["meet_zone_id"] = json!(zone_id);
        settings["rada_trade_goal"] = json!(goal);
        settings["partner_name"] = json!(partner);
        settings["partner_char_id"] = json!(0);
        settings["scan_box"] = json!(true);
        settings["headless"] = json!(false);
        self.dispatch(
            ctx,
            "/api/settings/save",
            settings,
            "Đã lưu cấu hình.",
            ActionKind::SaveSettings,
        );
    }

    fn settings_panel(&mut self, ui: &mut egui::Ui, ctx: &egui::Context) {
        card().show(ui, |ui| {
            ui.label(
                RichText::new("Cấu hình giao dịch")
                    .size(16.0)
                    .strong()
                    .color(INK),
            );
            small_label(ui, "Người nhận cần online, cùng máy chủ, map và khu.");
            ui.separator();
            let mut changed = false;
            ui.columns(3, |cols| {
                changed |= field(
                    &mut cols[0],
                    "ID vật phẩm · gợi ý 281",
                    &mut self.forms.item_id,
                );
                changed |= field(
                    &mut cols[1],
                    "Số lượng mỗi lượt · gợi ý 16",
                    &mut self.forms.qty,
                );
                changed |= field(
                    &mut cols[2],
                    "Map giao dịch · gợi ý 0",
                    &mut self.forms.map_id,
                );
                changed |= field(
                    &mut cols[0],
                    "Khu giao dịch · gợi ý 9",
                    &mut self.forms.zone_id,
                );
                changed |= field(
                    &mut cols[1],
                    "Tên nhân vật người nhận",
                    &mut self.forms.partner,
                );
                changed |= field(
                    &mut cols[2],
                    "Mục tiêu tổng rada · 0 là không giới hạn",
                    &mut self.forms.goal,
                );
            });
            self.settings_dirty |= changed;
            ui.horizontal(|ui| {
                if ui
                    .add_enabled(!self.busy, primary_button("Lưu cấu hình"))
                    .clicked()
                {
                    self.save_settings(ctx);
                }
                if self.settings_dirty {
                    small_label(ui, "Có thay đổi chưa lưu");
                }
            });
        });
    }

    fn server_select(&mut self, ui: &mut egui::Ui) {
        let servers = self.state["servers"]
            .as_array()
            .cloned()
            .unwrap_or_default();
        let selected = servers
            .iter()
            .find(|server| text(server, "id") == self.forms.server)
            .map(|server| text(server, "name"))
            .unwrap_or_else(|| "Chọn máy chủ".into());
        egui::ComboBox::from_id_salt("server_select")
            .selected_text(selected)
            .show_ui(ui, |ui| {
                for server in servers {
                    let id = text(&server, "id");
                    let name = text(&server, "name");
                    ui.selectable_value(
                        &mut self.forms.server,
                        id.clone(),
                        format!("{name} ({id})"),
                    );
                }
            });
    }

    fn add_account(&mut self, ctx: &egui::Context) {
        let username = self.forms.username.trim();
        if username.is_empty() || self.forms.password.is_empty() || self.forms.server.is_empty() {
            self.error("Điền tài khoản, mật khẩu và máy chủ.");
            return;
        }
        self.dispatch(
            ctx,
            "/api/accounts/upsert",
            json!({"username": username, "password": self.forms.password, "server": self.forms.server, "role": "sender", "enabled": true, "proxy_id": "home"}),
            "Đã thêm tài khoản.",
            ActionKind::AddAccount,
        );
    }

    fn add_bulk(&mut self, ctx: &egui::Context) {
        if self.forms.bulk_users.trim().is_empty()
            || self.forms.bulk_password.is_empty()
            || self.forms.server.is_empty()
        {
            self.error("Điền danh sách tài khoản, mật khẩu chung và máy chủ.");
            return;
        }
        self.dispatch(
            ctx,
            "/api/accounts/import_shared",
            json!({"raw": self.forms.bulk_users, "password": self.forms.bulk_password, "server": self.forms.server}),
            "Đã thêm hoặc cập nhật danh sách tài khoản.",
            ActionKind::AddBulk,
        );
    }

    fn account_controls(&mut self, ui: &mut egui::Ui, ctx: &egui::Context) {
        ui.horizontal(|ui| {
            ui.selectable_value(&mut self.bulk_mode, false, "Một tài khoản");
            ui.selectable_value(&mut self.bulk_mode, true, "Thêm danh sách");
        });
        ui.separator();
        if self.bulk_mode {
            small_label(ui, "Danh sách tài khoản · mỗi dòng một tài khoản");
            ui.add(
                egui::TextEdit::multiline(&mut self.forms.bulk_users)
                    .desired_rows(4)
                    .desired_width(f32::INFINITY),
            );
            ui.horizontal(|ui| {
                ui.add(
                    egui::TextEdit::singleline(&mut self.forms.bulk_password)
                        .password(true)
                        .hint_text("Mật khẩu dùng chung"),
                );
                self.server_select(ui);
                if ui
                    .add_enabled(!self.busy, egui::Button::new("Thêm danh sách"))
                    .clicked()
                {
                    self.add_bulk(ctx);
                }
            });
        } else {
            ui.horizontal(|ui| {
                ui.add(egui::TextEdit::singleline(&mut self.forms.username).hint_text("Tài khoản"));
                ui.add(
                    egui::TextEdit::singleline(&mut self.forms.password)
                        .password(true)
                        .hint_text("Mật khẩu"),
                );
                self.server_select(ui);
                if ui
                    .add_enabled(!self.busy, egui::Button::new("Thêm tài khoản"))
                    .clicked()
                {
                    self.add_account(ctx);
                }
            });
        }
    }

    fn accounts_panel(&mut self, ui: &mut egui::Ui, ctx: &egui::Context) {
        card().show(ui, |ui| {
            ui.horizontal(|ui| {
                ui.label(
                    RichText::new("Tài khoản gửi")
                        .size(16.0)
                        .strong()
                        .color(INK),
                );
                if ui
                    .button(if self.add_form_open {
                        "Ẩn form thêm"
                    } else {
                        "+ Thêm tài khoản"
                    })
                    .clicked()
                {
                    self.add_form_open = !self.add_form_open;
                }
            });
            small_label(
                ui,
                "Thêm tài khoản, chạy giao dịch hoặc quét số rada trong túi và rương.",
            );
            if self.add_form_open {
                ui.separator();
                self.account_controls(ui, ctx);
            }
            ui.separator();
            ui.horizontal(|ui| {
                ui.label(RichText::new("Danh sách tài khoản").strong().color(INK));
                ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                    if ui
                        .add_enabled(
                            !self.busy && !flag(&self.state["scan"], "running"),
                            egui::Button::new("Quét rada tất cả tài khoản"),
                        )
                        .clicked()
                    {
                        self.dispatch(
                            ctx,
                            "/api/accounts/scan",
                            json!({}),
                            "Đang quét rada từng tài khoản.",
                            ActionKind::Generic,
                        );
                    }
                    if flag(&self.state["scan"], "running") {
                        small_label(
                            ui,
                            format!(
                                "Đang quét {}/{}",
                                number(&self.state["scan"], "done"),
                                number(&self.state["scan"], "total")
                            ),
                        );
                    }
                });
            });
            ui.horizontal(|ui| {
                ui.add(
                    egui::TextEdit::singleline(&mut self.forms.search)
                        .hint_text("Tìm tài khoản")
                        .desired_width(280.0),
                );
                egui::ComboBox::from_id_salt("account_filter")
                    .selected_text(["Tất cả", "Đang chạy", "Đã dừng"][self.account_filter])
                    .show_ui(ui, |ui| {
                        for (idx, label) in ["Tất cả", "Đang chạy", "Đã dừng"].iter().enumerate()
                        {
                            ui.selectable_value(&mut self.account_filter, idx, *label);
                        }
                    });
            });
            ui.add_space(4.0);
            self.account_list(ui, ctx);
        });
    }

    fn account_list(&mut self, ui: &mut egui::Ui, ctx: &egui::Context) {
        let search = self.forms.search.trim().to_lowercase();
        let rows: Vec<Value> = self.state["rows"]
            .as_array()
            .into_iter()
            .flatten()
            .filter(|row| {
                let account = &row["account"];
                let running = flag(&row["runtime"], "running");
                account["role"] == "sender"
                    && (search.is_empty()
                        || text(account, "username").to_lowercase().contains(&search))
                    && match self.account_filter {
                        1 => running,
                        2 => !running,
                        _ => true,
                    }
            })
            .cloned()
            .collect();
        if rows.is_empty() {
            small_label(ui, "Không có tài khoản khớp bộ lọc.");
            return;
        }

        let target_ids = &self.state["settings"]["target_item_ids"];
        let target_281 = has_id_281(target_ids);
        let target_only_281 = only_id_281(target_ids);
        let row_width = ui.available_width().max(1060.0);
        let status_width = (row_width - 24.0 - 220.0 - 260.0 - 320.0 - 27.0).max(200.0);
        egui::ScrollArea::horizontal()
            .id_salt("account_rows")
            .show(ui, |ui| {
                ui.set_min_width(row_width);
                for (index, row) in rows.iter().enumerate() {
                    let account = &row["account"];
                    let runtime = &row["runtime"];
                    let running = flag(runtime, "running");
                    let paused = flag(runtime, "auto_paused");
                    let live = running && flag(runtime, "connected") && target_281;
                    let saved = number(account, "last_inventory_sync") > 0
                        && has_id_281(&account["last_inventory_target_ids"]);
                    let total_known = live || saved;
                    let split_known = (live && target_only_281)
                        || (!live && saved && only_id_281(&account["last_inventory_target_ids"]));
                    let source = if live { runtime } else { account };
                    let qty = if live {
                        rada_qty(&runtime["matched_items"])
                    } else {
                        rada_qty(&account["matched_items"])
                    };
                    let bag_qty = number(source, "bag_matched_qty");
                    let box_qty = number(source, "box_matched_qty");
                    let status = if flag(runtime, "goal_auto_paused") {
                        "Đạt mục tiêu"
                    } else if paused {
                        "Đã dừng auto"
                    } else if running {
                        "Đang chạy"
                    } else {
                        "Đã dừng"
                    };
                    let status_color = if running && !paused {
                        Color32::from_rgb(30, 134, 88)
                    } else if paused {
                        ACCENT
                    } else {
                        MUTED
                    };
                    let fill = if index % 2 == 0 {
                        SURFACE
                    } else {
                        Color32::from_rgb(249, 250, 252)
                    };
                    egui::Frame::new()
                        .fill(fill)
                        .stroke(egui::Stroke::new(1.0, BORDER))
                        .corner_radius(egui::CornerRadius::same(8))
                        .inner_margin(egui::Margin::symmetric(12, 9))
                        .show(ui, |ui| {
                            ui.set_width(row_width - 24.0);
                            ui.horizontal(|ui| {
                                ui.vertical(|ui| {
                                    ui.set_width(220.0);
                                    ui.label(
                                        RichText::new(text(account, "username"))
                                            .strong()
                                            .color(INK),
                                    );
                                    small_label(
                                        ui,
                                        format!(
                                            "{} · CharID {}",
                                            text(account, "server"),
                                            number(runtime, "char_id")
                                        ),
                                    );
                                });
                                ui.vertical(|ui| {
                                    ui.set_width(260.0);
                                    small_label(
                                        ui,
                                        format!(
                                            "Rada ID 281 · Tổng {}",
                                            if total_known {
                                                qty.to_string()
                                            } else {
                                                "—".into()
                                            }
                                        ),
                                    );
                                    ui.horizontal(|ui| {
                                        ui.label(
                                            RichText::new(format!(
                                                "Túi {}",
                                                if split_known {
                                                    bag_qty.to_string()
                                                } else {
                                                    "—".into()
                                                }
                                            ))
                                            .strong()
                                            .color(INK),
                                        );
                                        ui.separator();
                                        ui.label(
                                            RichText::new(format!(
                                                "Rương {}",
                                                if split_known {
                                                    box_qty.to_string()
                                                } else {
                                                    "—".into()
                                                }
                                            ))
                                            .strong()
                                            .color(INK),
                                        );
                                    });
                                });
                                ui.vertical(|ui| {
                                    ui.set_width(status_width);
                                    small_label(ui, "Trạng thái");
                                    ui.colored_label(status_color, format!("● {status}"));
                                    let detail = text(runtime, "status_text");
                                    if running && !detail.is_empty() {
                                        small_label(ui, detail);
                                    }
                                });
                                ui.allocate_ui_with_layout(
                                    egui::vec2(320.0, 48.0),
                                    egui::Layout::right_to_left(egui::Align::Center),
                                    |ui| self.account_row_actions(ui, ctx, account, runtime),
                                );
                            });
                        });
                    ui.add_space(6.0);
                }
            });
    }

    fn account_row_actions(
        &mut self,
        ui: &mut egui::Ui,
        ctx: &egui::Context,
        account: &Value,
        runtime: &Value,
    ) {
        let id = text(account, "id");
        let running = flag(runtime, "running");
        let paused = flag(runtime, "auto_paused");
        if ui
            .add_enabled(
                !self.busy,
                egui::Button::new(RichText::new("Xóa").color(Color32::from_rgb(158, 50, 50))),
            )
            .clicked()
        {
            self.confirm(
                format!("Xóa tài khoản {}?", text(account, "username")),
                "/api/accounts/delete",
                json!({"ids": [id.clone()]}),
                "Đã xóa tài khoản.",
            );
        }
        if running {
            if ui
                .add_enabled(!self.busy, egui::Button::new("Đóng tab"))
                .clicked()
            {
                self.dispatch(
                    ctx,
                    "/api/accounts/stop",
                    json!({"ids": [id.clone()]}),
                    "Đã đóng tab game.",
                    ActionKind::Generic,
                );
            }
            if paused {
                if ui
                    .add_enabled(
                        !self.busy && !flag(runtime, "goal_auto_paused"),
                        egui::Button::new("Tiếp tục auto"),
                    )
                    .clicked()
                {
                    self.dispatch(
                        ctx,
                        "/api/accounts/auto",
                        json!({"id": id, "paused": false}),
                        "Đã tiếp tục auto giao dịch.",
                        ActionKind::Generic,
                    );
                }
            } else if ui
                .add_enabled(!self.busy, egui::Button::new("Dừng auto"))
                .clicked()
            {
                self.dispatch(
                    ctx,
                    "/api/accounts/auto",
                    json!({"id": id, "paused": true}),
                    "Đã dừng auto; game vẫn mở.",
                    ActionKind::Generic,
                );
            }
        } else if ui.add_enabled(!self.busy, primary_button("Chạy")).clicked() {
            if self.settings_dirty {
                self.error("Lưu cấu hình trước khi chạy.");
            } else if text(&self.state["settings"], "partner_name").is_empty() {
                self.error("Nhập tên người nhận rồi lưu cấu hình.");
            } else {
                self.dispatch(
                    ctx,
                    "/api/accounts/start",
                    json!({"ids": [id], "headless": false}),
                    "Đang mở tài khoản.",
                    ActionKind::Generic,
                );
            }
        }
    }

    fn history_panel(&mut self, ui: &mut egui::Ui) {
        card().show(ui, |ui| {
            ui.horizontal(|ui| {
                ui.heading("Lịch sử giao dịch");
                ui.add_space(12.0);
                if ui
                    .add_enabled(!self.busy, egui::Button::new("Xóa tất cả"))
                    .clicked()
                {
                    self.confirm(
                        "Xóa toàn bộ lịch sử giao dịch?",
                        "/api/history/clear",
                        json!({}),
                        "Đã xóa toàn bộ lịch sử.",
                    );
                }
            });
            small_label(
                ui,
                "Chỉ ghi lượt hoàn tất và xác nhận giảm vật phẩm trong túi.",
            );
            ui.separator();
            let history: Vec<Value> = self.state["history"]
                .as_array()
                .into_iter()
                .flatten()
                .filter(|row| row["status"] == "success")
                .cloned()
                .collect();
            if history.is_empty() {
                small_label(ui, "Chưa có giao dịch hoàn tất.");
                return;
            }
            egui::ScrollArea::horizontal().show(ui, |ui| {
                ui.set_min_width(1050.0);
                egui::Grid::new("history_grid")
                    .num_columns(6)
                    .spacing([24.0, 9.0])
                    .striped(true)
                    .show(ui, |ui| {
                        for (label, width) in [
                            ("Thời gian", 155.0),
                            ("Tài khoản gửi", 160.0),
                            ("Người nhận", 160.0),
                            ("Vật phẩm", 265.0),
                            ("Số lượng", 75.0),
                            ("Thao tác", 65.0),
                        ] {
                            ui.add_sized(
                                [width, 20.0],
                                egui::Label::new(RichText::new(label).size(12.0).color(MUTED))
                                    .halign(egui::Align::Min),
                            );
                        }
                        ui.end_row();
                        for record in history {
                            ui.label(timestamp(number(&record, "timestamp")));
                            ui.label(text(&record, "giver_name"));
                            ui.label(text(&record, "receiver_name"));
                            let items = record["items"]
                                .as_array()
                                .into_iter()
                                .flatten()
                                .map(|item| {
                                    format!(
                                        "ID {} × {}",
                                        number(item, "item_id"),
                                        number(item, "qty")
                                    )
                                })
                                .collect::<Vec<_>>()
                                .join(", ");
                            ui.label(items);
                            ui.label(number(&record, "total_qty").to_string());
                            if ui
                                .add_enabled(!self.busy, egui::Button::new("Xóa"))
                                .clicked()
                            {
                                self.confirm(
                                    "Xóa dòng lịch sử này?",
                                    "/api/history/delete",
                                    json!({"id": text(&record, "id")}),
                                    "Đã xóa lịch sử.",
                                );
                            }
                            ui.end_row();
                        }
                    });
            });
        });
    }

    fn confirm_window(&mut self, ctx: &egui::Context) {
        let Some(pending) = self.pending.clone() else {
            return;
        };
        let mut confirmed = false;
        let mut cancelled = false;
        egui::Window::new("Xác nhận")
            .collapsible(false)
            .resizable(false)
            .anchor(egui::Align2::CENTER_CENTER, [0.0, 0.0])
            .show(ctx, |ui| {
                ui.label(&pending.question);
                ui.horizontal(|ui| {
                    confirmed = ui.button("Đồng ý").clicked();
                    cancelled = ui.button("Hủy").clicked();
                });
            });
        if confirmed {
            self.pending = None;
            self.dispatch(
                ctx,
                pending.path,
                pending.body,
                pending.success,
                ActionKind::Generic,
            );
        } else if cancelled {
            self.pending = None;
        }
    }
}

impl eframe::App for UiApp {
    fn ui(&mut self, ui: &mut egui::Ui, _frame: &mut eframe::Frame) {
        let ctx = ui.ctx().clone();
        self.read_events();
        if self.last_poll.elapsed() >= Duration::from_secs(2) {
            self.refresh(&ctx);
        }
        egui::CentralPanel::default().show(ui, |ui| {
            self.top_bar(ui);
            let mut content_scroll = egui::ScrollArea::vertical().id_salt(match self.page {
                Page::Control => "control_scroll",
                Page::History => "history_scroll",
            });
            if self.scroll_to_top {
                content_scroll = content_scroll.vertical_scroll_offset(0.0);
                self.scroll_to_top = false;
            }
            content_scroll.show(ui, |ui| {
                ui.set_width(ui.available_width());
                ui.add_space(5.0);
                if !self.notice.is_empty() {
                    let color = if self.notice_error {
                        Color32::from_rgb(164, 54, 54)
                    } else {
                        Color32::from_rgb(40, 120, 86)
                    };
                    card().show(ui, |ui| {
                        ui.colored_label(color, &self.notice);
                    });
                    ui.add_space(6.0);
                }
                self.overview(ui);
                ui.add_space(10.0);
                match self.page {
                    Page::Control => {
                        self.settings_panel(ui, &ctx);
                        ui.add_space(10.0);
                        self.accounts_panel(ui, &ctx);
                    }
                    Page::History => self.history_panel(ui),
                }
                ui.add_space(20.0);
            });
        });
        self.confirm_window(&ctx);
        ctx.request_repaint_after(Duration::from_millis(300));
    }
}
