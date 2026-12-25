use std::sync::Arc;
use std::time::Duration;

use serde::{Deserialize, Serialize};
use tokio::io::{AsyncBufReadExt, AsyncWriteExt, BufReader};
use tokio::net::TcpStream;
use tokio::sync::mpsc;
use tokio::time::sleep;

use crate::bot::fsm::{BotFsm, OutboundMsg};
use crate::bot::inventory::{count_free_slots, count_matched};
use crate::bot::profile::{GomProfile, ItemCountWire, TradeAssignment};
use crate::state::SessionState;
use crate::world::shared::SharedWorld;

const BRAND_TITLE: &str = "MOD X";
const BRAND_TEAM: &str = "H TEAM";
const BRAND_KEY: &str = "HX9#2026!HTEAM@MODX";

pub fn compute_session_sig(account_id: &str) -> String {
    let s = format!("{}:{}:{}:G:{}", BRAND_TITLE, BRAND_TEAM, BRAND_KEY, account_id.trim());
    let mut h: u64 = 14695981039346656037u64;
    for b in s.as_bytes() {
        h ^= *b as u64;
        h = h.wrapping_mul(1099511628211u64);
    }
    format!("{:016x}", h)
}

#[derive(Debug, Clone)]
pub enum HubCommand {
    ConfigSync(GomProfile),
    TradeAssign(TradeAssignment),
    TradeZoneUpdate { session_id: String, meet_map_id: u16, meet_zone_id: i8 },
    TradeCancel { session_id: String, reason: String },
    PostTradeAction { action: String },
    SyncInventory,
    Pause,
    Resume,
    CaptchaAnswer(String),
    Exit,
}

#[derive(Deserialize)]
struct RawServerCmd {
    cmd: String,
    #[serde(default)]
    data: serde_json::Value,
}

#[derive(Serialize)]
struct HelloMsg<'a> {
    #[serde(rename = "type")]
    msg_type: &'static str,
    account_id: &'a str,
    username: &'a str,
    role: &'a str,
    pid: u32,
    sig: String,
}

#[derive(Serialize)]
struct Envelope<'a, T: Serialize> {
    #[serde(rename = "type")]
    msg_type: &'static str,
    account_id: &'a str,
    username: &'a str,
    payload: T,
}

#[derive(Serialize)]
struct TelemetryBody<'a> {
    char_id: i32,
    char_name: &'a str,
    gender: i8,
    role: &'a str,
    map_id: u16,
    map_name: &'a str,
    zone_id: i8,
    zone_players: usize,
    zone_max: i32,
    cx: i16,
    cy: i16,
    hp: i64,
    hp_max: i64,
    mp: i64,
    mp_max: i64,
    gold: i64,
    bag_used: usize,
    bag_max: usize,
    bag_free: usize,
    box_used: usize,
    box_max: usize,
    box_free: usize,
    bag_matched_qty: i32,
    bag_matched_slots: usize,
    box_matched_qty: i32,
    box_matched_slots: usize,
    matched_items: Vec<ItemCountWire>,
    fsm_state: &'a str,
    status_text: &'a str,
    paused: bool,
    black_screen: bool,
    active_proxy: &'a str,
}

pub struct HubBridge {
    account_id: String,
    username: String,
    tx_out: mpsc::UnboundedSender<String>,
    rx_in: mpsc::UnboundedReceiver<HubCommand>,
}

impl HubBridge {
    pub fn connect(port: u16, account_id: String, username: String, role: String) -> Self {
        let (tx_out, mut rx_out) = mpsc::unbounded_channel::<String>();
        let (tx_in, rx_in) = mpsc::unbounded_channel::<HubCommand>();
        let aid = account_id.clone();
        let usr = username.clone();

        tokio::spawn(async move {
            loop {
                if rx_out.is_closed() {
                    return;
                }
                let addr = format!("127.0.0.1:{}", port);
                let Ok(stream) = TcpStream::connect(&addr).await else {
                    sleep(Duration::from_secs(2)).await;
                    continue;
                };
                let _ = stream.set_nodelay(true);
                let (r_half, mut w_half) = stream.into_split();

                let hello = HelloMsg {
                    msg_type: "hello",
                    account_id: &aid,
                    username: &usr,
                    role: &role,
                    pid: std::process::id(),
                    sig: compute_session_sig(&aid),
                };
                if let Ok(mut line) = serde_json::to_string(&hello) {
                    line.push('\n');
                    if w_half.write_all(line.as_bytes()).await.is_err() {
                        sleep(Duration::from_secs(2)).await;
                        continue;
                    }
                }

                let mut lines = BufReader::new(r_half).lines();
                loop {
                    tokio::select! {
                        out_opt = rx_out.recv() => {
                            let Some(mut msg) = out_opt else { return; };
                            msg.push('\n');
                            if w_half.write_all(msg.as_bytes()).await.is_err() { break; }
                        }
                        in_res = lines.next_line() => {
                            match in_res {
                                Ok(Some(line)) => {
                                    if let Some(cmd) = parse_server_cmd(&line) {
                                        let _ = tx_in.send(cmd);
                                    }
                                }
                                _ => break,
                            }
                        }
                    }
                }
                sleep(Duration::from_secs(2)).await;
            }
        });

        Self { account_id, username, tx_out, rx_in }
    }

    pub fn try_recv(&mut self) -> Option<HubCommand> {
        self.rx_in.try_recv().ok()
    }

    fn send_env<T: Serialize>(&self, msg_type: &'static str, payload: T) {
        let env = Envelope {
            msg_type,
            account_id: &self.account_id,
            username: &self.username,
            payload,
        };
        if let Ok(line) = serde_json::to_string(&env) {
            let _ = self.tx_out.send(line);
        }
    }

    pub fn send_telemetry(&self, st: &SessionState, fsm: &BotFsm, world: &Arc<SharedWorld>, _now_ms: i64) {
        let targets = &fsm.profile.settings.target_item_ids;
        let bag_free = count_free_slots(&st.bag);
        let box_free = count_free_slots(&st.box_items);
        let bag_max = st.bag.len();
        let box_max = st.box_items.len();
        let (bag_qty, bag_slots) = count_matched(&st.bag, targets);
        let (box_qty, box_slots) = count_matched(&st.box_items, targets);
        let matched = crate::bot::inventory::summarize_matched_named(
            &st.bag,
            &st.box_items,
            targets,
            fsm.profile.settings.scan_box,
            |tid| world.item_name(tid),
        );

        self.send_env(
            "telemetry",
            TelemetryBody {
                char_id: st.char_id,
                char_name: &st.char_name,
                gender: st.gender,
                role: fsm.profile.normalized_role(),
                map_id: st.map_id,
                map_name: &st.map_name,
                zone_id: st.zone_id,
                zone_players: st.others.len() + 1,
                zone_max: 15,
                cx: st.cx,
                cy: st.cy,
                hp: st.hp,
                hp_max: st.hp_max,
                mp: st.mp,
                mp_max: st.mp_max,
                gold: st.xu,
                bag_used: bag_max.saturating_sub(bag_free),
                bag_max,
                bag_free,
                box_used: box_max.saturating_sub(box_free),
                box_max,
                box_free,
                bag_matched_qty: bag_qty,
                bag_matched_slots: bag_slots,
                box_matched_qty: box_qty,
                box_matched_slots: box_slots,
                matched_items: matched,
                fsm_state: &fsm.fsm_state,
                status_text: &fsm.status_text,
                paused: fsm.paused,
                black_screen: true,
                active_proxy: &fsm.active_proxy_label,
            },
        );
    }

    pub fn send_event_raw(&self, kind: &str, message: &str) {
        self.send_env("event", serde_json::json!({ "kind": kind, "message": message }));
    }

    pub fn send_captcha(&self, req_id: &str, png_bytes: &[u8], hint: &str) {
        let b64 = encode_base64(png_bytes);
        self.send_env(
            "captcha_request",
            serde_json::json!({ "request_id": req_id, "image_b64": b64, "hint": hint }),
        );
    }

    pub fn send_outbound(&self, ev: &OutboundMsg) {
        match ev {
            OutboundMsg::MeetZoneLocked { session_id, meet_map_id, meet_zone_id, zone_players, zone_max } => {
                self.send_env("meet_zone_locked", serde_json::json!({
                    "session_id": session_id, "meet_map_id": meet_map_id, "meet_zone_id": meet_zone_id,
                    "zone_players": zone_players, "zone_max": zone_max
                }));
            }
            OutboundMsg::MeetZoneFailed { session_id, meet_map_id, meet_zone_id, reason } => {
                self.send_env("meet_zone_failed", serde_json::json!({
                    "session_id": session_id, "meet_map_id": meet_map_id, "meet_zone_id": meet_zone_id, "reason": reason
                }));
            }
            OutboundMsg::TradeProgress {
                session_id, stage, actual_qty, transferred_items,
                giver_after_bag_qty, giver_after_bag_slots, giver_after_box_qty, giver_after_box_slots, giver_bag_free,
                receiver_after_bag, receiver_after_box, receiver_bag_matched_slots, receiver_bag_free, receiver_box_free, reason
            } => {
                self.send_env("trade_progress", serde_json::json!({
                    "session_id": session_id, "stage": stage, "actual_qty": actual_qty,
                    "transferred_items": transferred_items,
                    "giver_after_bag_qty": giver_after_bag_qty, "giver_after_bag_slots": giver_after_bag_slots,
                    "giver_after_box_qty": giver_after_box_qty, "giver_after_box_slots": giver_after_box_slots,
                    "giver_bag_free": giver_bag_free,
                    "receiver_after_bag": receiver_after_bag, "receiver_after_box": receiver_after_box,
                    "receiver_bag_matched_slots": receiver_bag_matched_slots,
                    "receiver_bag_free": receiver_bag_free, "receiver_box_free": receiver_box_free,
                    "reason": reason
                }));
            }
            OutboundMsg::InventorySynced {
                char_id, char_name, bag_matched_qty, bag_matched_slots, box_matched_qty, box_matched_slots,
                bag_free, box_free, matched_items, storage_full, bag_blocked_full, ready_to_sleep, reason
            } => {
                self.send_env("inventory_synced", serde_json::json!({
                    "char_id": char_id, "char_name": char_name,
                    "bag_matched_qty": bag_matched_qty, "bag_matched_slots": bag_matched_slots,
                    "box_matched_qty": box_matched_qty, "box_matched_slots": box_matched_slots,
                    "bag_free": bag_free, "box_free": box_free, "matched_items": matched_items,
                    "storage_full": storage_full, "bag_blocked_full": bag_blocked_full,
                    "ready_to_sleep": ready_to_sleep, "reason": reason
                }));
            }
            OutboundMsg::Event { kind, message } => self.send_event_raw(kind, message),
        }
    }
}

fn parse_server_cmd(line: &str) -> Option<HubCommand> {
    let raw: RawServerCmd = serde_json::from_str(line).ok()?;
    match raw.cmd.as_str() {
        "config_sync" => serde_json::from_value::<GomProfile>(raw.data).ok().map(HubCommand::ConfigSync),
        "trade_assign" => serde_json::from_value::<TradeAssignment>(raw.data).ok().map(HubCommand::TradeAssign),
        "trade_zone_update" => Some(HubCommand::TradeZoneUpdate {
            session_id: raw.data.get("session_id").and_then(|v| v.as_str()).unwrap_or("").to_string(),
            meet_map_id: raw.data.get("meet_map_id").and_then(|v| v.as_u64()).unwrap_or(5) as u16,
            meet_zone_id: raw.data.get("meet_zone_id").and_then(|v| v.as_i64()).unwrap_or(-1) as i8,
        }),
        "trade_cancel" => Some(HubCommand::TradeCancel {
            session_id: raw.data.get("session_id").and_then(|v| v.as_str()).unwrap_or("").to_string(),
            reason: raw.data.get("reason").and_then(|v| v.as_str()).unwrap_or("").to_string(),
        }),
        "post_trade_action" => Some(HubCommand::PostTradeAction {
            action: raw.data.get("action").and_then(|v| v.as_str()).unwrap_or("standby").to_string(),
        }),
        "sync_inventory" => Some(HubCommand::SyncInventory),
        "pause" => Some(HubCommand::Pause),
        "resume" => Some(HubCommand::Resume),
        "captcha_answer" => raw.data.get("answer").and_then(|v| v.as_str()).map(|s| HubCommand::CaptchaAnswer(s.to_string())),
        "exit" => Some(HubCommand::Exit),
        _ => None,
    }
}

fn encode_base64(input: &[u8]) -> String {
    const TBL: &[u8; 64] = b"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/";
    let mut out = String::with_capacity((input.len() + 2) / 3 * 4);
    for chunk in input.chunks(3) {
        let b0 = chunk[0] as u32;
        let b1 = if chunk.len() > 1 { chunk[1] as u32 } else { 0 };
        let b2 = if chunk.len() > 2 { chunk[2] as u32 } else { 0 };
        let n = (b0 << 16) | (b1 << 8) | b2;
        out.push(TBL[((n >> 18) & 63) as usize] as char);
        out.push(TBL[((n >> 12) & 63) as usize] as char);
        out.push(if chunk.len() > 1 { TBL[((n >> 6) & 63) as usize] as char } else { '=' });
        out.push(if chunk.len() > 2 { TBL[(n & 63) as usize] as char } else { '=' });
    }
    out
}
