use crate::backend::api_request;
use chrono::{DateTime, Local, Utc};
use eframe::egui::{self, Color32, RichText};
use serde_json::{Value, json};
use std::fs;
use std::sync::mpsc::{self, Receiver, Sender};
use std::thread;
use std::time::{Duration, Instant};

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
    ui.label(
        RichText::new(label.into())
            .size(12.0)
            .color(Color32::from_rgb(105, 119, 136)),
    );
}

fn field(ui: &mut egui::Ui, label: &str, value: &mut String) -> bool {
    small_label(ui, label);
    ui.add(egui::TextEdit::singleline(value).desired_width(f32::INFINITY))
        .changed()
}

impl UiApp {
    pub fn new(cc: &eframe::CreationContext<'_>, base: String, initial: Value) -> Self {
        cc.egui_ctx.set_visuals(egui::Visuals::light());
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
        style.spacing.item_spacing = egui::vec2(10.0, 10.0);
        style
            .text_styles
            .insert(egui::TextStyle::Body, egui::FontId::proportional(15.0));
        style
            .text_styles
            .insert(egui::TextStyle::Button, egui::FontId::proportional(14.0));
        style
            .text_styles
            .insert(egui::TextStyle::Heading, egui::FontId::proportional(20.0));
        cc.egui_ctx.set_global_style(style);
        let (tx, rx) = mpsc::channel();
        let mut app = Self {
            base,
            state: Value::Null,
            tx,
            rx,
            forms: Forms::default(),
            settings_dirty: false,
            bulk_mode: false,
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
        egui::Frame::new().fill(Color32::WHITE).show(ui, |ui| {
            ui.add_space(7.0);
            ui.horizontal(|ui| {
                ui.heading("Giao dịch vật phẩm");
                ui.separator();
                small_label(ui, "Quản lý tài khoản gửi");
                ui.with_layout(egui::Layout::right_to_left(egui::Align::Center), |ui| {
                    if self.busy {
                        small_label(ui, "Đang xử lý...");
                    } else {
                        small_label(ui, text(&self.state, "sheet_status"));
                    }
                });
            });
            ui.add_space(7.0);
        });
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
            for (column, (label, value)) in cols.iter_mut().zip([
                ("Tài khoản gửi", senders.len().to_string()),
                ("Đang chạy", running.to_string()),
                ("Rada đã đồng bộ", synced.to_string()),
                ("Đã giao dịch ID 281", traded.to_string()),
            ]) {
                egui::Frame::group(column.style()).show(column, |ui| {
                    small_label(ui, label);
                    ui.label(RichText::new(value).size(22.0).strong());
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
        egui::Frame::group(ui.style()).show(ui, |ui| {
            ui.heading("Cấu hình giao dịch");
            small_label(ui, "Người nhận cần online, cùng máy chủ, map và khu.");
            ui.separator();
            let mut changed = false;
            ui.columns(2, |cols| {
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
                    &mut cols[0],
                    "Map giao dịch · gợi ý 0",
                    &mut self.forms.map_id,
                );
                changed |= field(
                    &mut cols[1],
                    "Khu giao dịch · gợi ý 9",
                    &mut self.forms.zone_id,
                );
            });
            changed |= field(ui, "Tên nhân vật người nhận", &mut self.forms.partner);
            changed |= field(
                ui,
                "Mục tiêu tổng rada ID 281 · 0 là không giới hạn",
                &mut self.forms.goal,
            );
            self.settings_dirty |= changed;
            ui.horizontal(|ui| {
                if ui
                    .add_enabled(!self.busy, egui::Button::new("Lưu cấu hình"))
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
        egui::Frame::group(ui.style()).show(ui, |ui| {
            ui.heading("Tài khoản gửi");
            small_label(
                ui,
                "Thêm tài khoản, chạy giao dịch hoặc quét số rada trong túi và rương.",
            );
            ui.separator();
            self.account_controls(ui, ctx);
            ui.separator();
            ui.horizontal(|ui| {
                ui.label("Danh sách tài khoản");
                if ui
                    .add_enabled(
                        !self.busy && !flag(&self.state["scan"], "running"),
                        egui::Button::new("Quét rada tất cả acc"),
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
            ui.horizontal(|ui| {
                ui.add(
                    egui::TextEdit::singleline(&mut self.forms.search)
                        .hint_text("Tìm tài khoản")
                        .desired_width(240.0),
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
        let target_281 = has_id_281(&self.state["settings"]["target_item_ids"]);
        egui::ScrollArea::horizontal().show(ui, |ui| {
            ui.set_min_width(1000.0);
            egui::Grid::new("accounts_grid")
                .num_columns(4)
                .spacing([18.0, 10.0])
                .striped(true)
                .show(ui, |ui| {
                    for (label, width) in [
                        ("Tài khoản", 200.0),
                        ("Rada ID 281", 110.0),
                        ("Trạng thái", 310.0),
                        ("Thao tác", 360.0),
                    ] {
                        ui.add_sized(
                            [width, 20.0],
                            egui::Label::new(
                                RichText::new(label)
                                    .size(12.0)
                                    .color(Color32::from_rgb(105, 119, 136)),
                            ),
                        );
                    }
                    ui.end_row();
                    for row in rows {
                        let account = &row["account"];
                        let runtime = &row["runtime"];
                        let id = text(account, "id");
                        let running = flag(runtime, "running");
                        let paused = flag(runtime, "auto_paused");
                        let live = running && flag(runtime, "connected") && target_281;
                        let known = live
                            || (number(account, "last_inventory_sync") > 0
                                && has_id_281(&account["last_inventory_target_ids"]));
                        let qty = if live {
                            rada_qty(&runtime["matched_items"])
                        } else {
                            rada_qty(&account["matched_items"])
                        };
                        ui.vertical(|ui| {
                            ui.set_min_width(200.0);
                            ui.label(RichText::new(text(account, "username")).strong());
                            small_label(
                                ui,
                                format!(
                                    "{} · CharID {}",
                                    text(account, "server"),
                                    number(runtime, "char_id")
                                ),
                            );
                        });
                        ui.add_sized(
                            [110.0, 24.0],
                            egui::Label::new(if known { qty.to_string() } else { "—".into() }),
                        );
                        ui.vertical(|ui| {
                            ui.set_min_width(310.0);
                            let status = if flag(runtime, "goal_auto_paused") {
                                "Đạt mục tiêu"
                            } else if paused {
                                "Đã dừng auto"
                            } else if running {
                                "Đang chạy"
                            } else {
                                "Đã dừng"
                            };
                            ui.label(status);
                            small_label(ui, text(runtime, "status_text"));
                        });
                        ui.horizontal(|ui| {
                            ui.set_min_width(360.0);
                            if ui
                                .add_enabled(!self.busy && !running, egui::Button::new("Chạy"))
                                .clicked()
                            {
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
                            if running {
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
                            }
                            if ui
                                .add_enabled(!self.busy && running, egui::Button::new("Đóng tab"))
                                .clicked()
                            {
                                self.dispatch(
                                    ctx,
                                    "/api/accounts/stop",
                                    json!({"ids": [id]}),
                                    "Đã đóng tab game.",
                                    ActionKind::Generic,
                                );
                            }
                            if ui
                                .add_enabled(
                                    !self.busy,
                                    egui::Button::new(
                                        RichText::new("Xóa").color(Color32::from_rgb(158, 50, 50)),
                                    ),
                                )
                                .clicked()
                            {
                                self.confirm(
                                    format!("Xóa tài khoản {}?", text(account, "username")),
                                    "/api/accounts/delete",
                                    json!({"ids": [id]}),
                                    "Đã xóa tài khoản.",
                                );
                            }
                        });
                        ui.end_row();
                    }
                });
        });
    }

    fn history_panel(&mut self, ui: &mut egui::Ui) {
        egui::Frame::group(ui.style()).show(ui, |ui| {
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
                            ("", 55.0),
                        ] {
                            ui.add_sized(
                                [width, 20.0],
                                egui::Label::new(
                                    RichText::new(label)
                                        .size(12.0)
                                        .color(Color32::from_rgb(105, 119, 136)),
                                ),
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
            egui::ScrollArea::vertical().show(ui, |ui| {
                ui.set_max_width(1240.0);
                ui.add_space(12.0);
                if !self.notice.is_empty() {
                    let color = if self.notice_error {
                        Color32::from_rgb(164, 54, 54)
                    } else {
                        Color32::from_rgb(45, 95, 133)
                    };
                    ui.colored_label(color, &self.notice);
                    ui.add_space(6.0);
                }
                self.overview(ui);
                ui.add_space(12.0);
                self.settings_panel(ui, &ctx);
                ui.add_space(12.0);
                self.accounts_panel(ui, &ctx);
                ui.add_space(12.0);
                self.history_panel(ui);
                ui.add_space(20.0);
            });
        });
        self.confirm_window(&ctx);
        ctx.request_repaint_after(Duration::from_millis(300));
    }
}
