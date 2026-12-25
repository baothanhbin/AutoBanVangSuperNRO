use serde::{Deserialize, Serialize};

pub const MAP_DAO_KAME: u16 = 5;
pub const MAP_SIEU_THI: u16 = 84;
pub const MAX_TRADE_SLOTS: usize = 8;

#[derive(Clone, Debug, Serialize, Deserialize, PartialEq, Eq)]
pub struct ItemCountWire {
    pub item_id: i16,
    #[serde(default, skip_serializing_if = "String::is_empty")]
    pub name: String,
    pub qty: i32,
    #[serde(default, skip_serializing_if = "is_zero_usize")]
    pub slots: usize,
}

fn is_zero_usize(v: &usize) -> bool {
    *v == 0
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(default)]
pub struct GomSettings {
    pub target_item_ids: Vec<i16>,
    pub scan_box: bool,
    pub auto_store_box: bool,
    pub strict_char_id_lock: bool,
    pub auto_stop_when_done: bool,
    pub keep_receiver_open: bool,
    pub meet_map_id: u16,
    pub meet_zone_id: i8,
    pub trade_timeout_sec: i32,
    pub game_speed: f64,
    pub char_speed: i32,
}

impl Default for GomSettings {
    fn default() -> Self {
        Self {
            target_item_ids: vec![457],
            scan_box: true,
            auto_store_box: true,
            strict_char_id_lock: true,
            auto_stop_when_done: true,
            keep_receiver_open: true,
            meet_map_id: MAP_DAO_KAME,
            meet_zone_id: -1,
            trade_timeout_sec: 100,
            game_speed: 1.5,
            char_speed: 9,
        }
    }
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(default)]
pub struct GomProfile {
    pub role: String, // "receiver" | "sender"
    pub locked_char_id: i32,
    pub settings: GomSettings,
}

pub type FarmProfile = GomProfile;

impl Default for GomProfile {
    fn default() -> Self {
        Self {
            role: "sender".into(),
            locked_char_id: 0,
            settings: GomSettings::default(),
        }
    }
}

impl GomProfile {
    pub fn normalized_role(&self) -> &'static str {
        if self.role.trim().eq_ignore_ascii_case("receiver") {
            "receiver"
        } else {
            "sender"
        }
    }

    pub fn is_receiver(&self) -> bool {
        self.normalized_role() == "receiver"
    }
}

#[derive(Clone, Debug, Serialize, Deserialize)]
#[serde(default)]
pub struct TradeAssignment {
    pub session_id: String,
    pub role: String, // "giver" | "receiver"
    pub partner_char_id: i32,
    pub partner_char_name: String,
    pub target_item_ids: Vec<i16>,
    pub max_slots: usize,
    pub meet_map_id: u16,
    pub meet_zone_id: i8,
    pub is_zone_picker: bool,
    pub pre_action: String, // "none" | "withdraw_items" | "store_items"
    pub timeout_sec: i32,
    pub strict_char_lock: bool,
}

impl Default for TradeAssignment {
    fn default() -> Self {
        Self {
            session_id: String::new(),
            role: "giver".into(),
            partner_char_id: 0,
            partner_char_name: String::new(),
            target_item_ids: vec![457],
            max_slots: MAX_TRADE_SLOTS,
            meet_map_id: MAP_DAO_KAME,
            meet_zone_id: -1,
            is_zone_picker: false,
            pre_action: "none".into(),
            timeout_sec: 100,
            strict_char_lock: true,
        }
    }
}

impl TradeAssignment {
    pub fn is_giver(&self) -> bool {
        self.role.eq_ignore_ascii_case("giver")
    }
}
