use std::sync::Arc;

use crate::bot::inventory::{count_free_slots, count_matched, summarize_matched_named};
use crate::bot::profile::{GomProfile, ItemCountWire, TradeAssignment};
use crate::bot::trade::TradeEngine;
use crate::proto::codec::Packet;
use crate::proto::tx;
use crate::state::SessionState;
use crate::world::graph::MapGraph;
use crate::world::shared::SharedWorld;
use crate::world::xmap::Navigator;

#[derive(Clone, Debug)]
pub enum OutboundMsg {
    MeetZoneLocked {
        session_id: String,
        meet_map_id: u16,
        meet_zone_id: i8,
        zone_players: usize,
        zone_max: i32,
    },
    MeetZoneFailed {
        session_id: String,
        meet_map_id: u16,
        meet_zone_id: i8,
        reason: String,
    },
    TradeProgress {
        session_id: String,
        stage: String,
        actual_qty: i32,
        transferred_items: Vec<ItemCountWire>,
        giver_after_bag_qty: i32,
        giver_after_bag_slots: usize,
        giver_after_box_qty: i32,
        giver_after_box_slots: usize,
        giver_bag_free: i32,
        receiver_after_bag: i32,
        receiver_after_box: i32,
        receiver_bag_matched_slots: usize,
        receiver_bag_free: i32,
        receiver_box_free: i32,
        reason: String,
    },
    InventorySynced {
        char_id: i32,
        char_name: String,
        bag_matched_qty: i32,
        bag_matched_slots: usize,
        box_matched_qty: i32,
        box_matched_slots: usize,
        bag_free: usize,
        box_free: usize,
        matched_items: Vec<ItemCountWire>,
        storage_full: bool,
        bag_blocked_full: bool,
        ready_to_sleep: bool,
        reason: String,
    },
    #[allow(dead_code)]
    Event {
        kind: String,
        message: String,
    },
}

impl OutboundMsg {
    #[allow(clippy::too_many_arguments)]
    pub fn trade_progress(
        sid: &str,
        stage: &str,
        actual_qty: i32,
        transferred_items: Vec<ItemCountWire>,
        giver_after_bag_qty: i32,
        giver_after_box_qty: i32,
        giver_bag_free: i32,
        receiver_after_bag: i32,
        receiver_after_box: i32,
        receiver_bag_free: i32,
        receiver_box_free: i32,
        reason: &str,
    ) -> Self {
        Self::trade_progress_with_slots(
            sid, stage, actual_qty, transferred_items,
            giver_after_bag_qty, 0, giver_after_box_qty, 0, giver_bag_free,
            receiver_after_bag, receiver_after_box, 0, receiver_bag_free, receiver_box_free, reason,
        )
    }

    #[allow(clippy::too_many_arguments)]
    pub fn trade_progress_with_slots(
        sid: &str,
        stage: &str,
        actual_qty: i32,
        transferred_items: Vec<ItemCountWire>,
        giver_after_bag_qty: i32,
        giver_after_bag_slots: usize,
        giver_after_box_qty: i32,
        giver_after_box_slots: usize,
        giver_bag_free: i32,
        receiver_after_bag: i32,
        receiver_after_box: i32,
        receiver_bag_matched_slots: usize,
        receiver_bag_free: i32,
        receiver_box_free: i32,
        reason: &str,
    ) -> Self {
        Self::TradeProgress {
            session_id: sid.to_string(),
            stage: stage.to_string(),
            actual_qty,
            transferred_items,
            giver_after_bag_qty,
            giver_after_bag_slots,
            giver_after_box_qty,
            giver_after_box_slots,
            giver_bag_free,
            receiver_after_bag,
            receiver_after_box,
            receiver_bag_matched_slots,
            receiver_bag_free,
            receiver_box_free,
            reason: reason.to_string(),
        }
    }

    pub fn inventory_synced(
        st: &SessionState,
        profile: &GomProfile,
        world: &Arc<SharedWorld>,
        ready_to_sleep: bool,
        bag_blocked_full: bool,
        reason: &str,
    ) -> Self {
        let targets = &profile.settings.target_item_ids;
        let (bag_qty, bag_slots) = count_matched(&st.bag, targets);
        let (box_qty, box_slots) = count_matched(&st.box_items, targets);
        let bag_free = count_free_slots(&st.bag);
        let box_free = count_free_slots(&st.box_items);
        let storage_full = profile.is_receiver()
            && bag_free == 0
            && (!profile.settings.auto_store_box || box_free == 0 || bag_slots == 0);
        let matched_items = summarize_matched_named(
            &st.bag,
            &st.box_items,
            targets,
            profile.settings.scan_box,
            |tid| world.item_name(tid),
        );
        Self::InventorySynced {
            char_id: st.char_id,
            char_name: st.char_name.clone(),
            bag_matched_qty: bag_qty,
            bag_matched_slots: bag_slots,
            box_matched_qty: box_qty,
            box_matched_slots: box_slots,
            bag_free,
            box_free,
            matched_items,
            storage_full,
            bag_blocked_full,
            ready_to_sleep,
            reason: reason.to_string(),
        }
    }
}

pub struct BotFsm {
    pub profile: GomProfile,
    pub account_id: String,
    pub server_host: String,
    pub active_proxy_label: String,
    pub fsm_state: String,
    pub status_text: String,
    pub paused: bool,
    pub should_exit: bool,
    pub nav: Navigator,
    pub trade: TradeEngine,
    pub pending_outbound: Vec<OutboundMsg>,

    initial_sync_sent: bool,
    seen_box_synced: bool,
    sync_requested: bool,
    last_sync_at: i64,
    last_revive_at: i64,
    last_bean_at: i64,
    captcha_queue: Vec<char>,
    last_cap_char_at: i64,
    post_done_stop_at: i64,
}

impl BotFsm {
    pub fn new(profile: GomProfile) -> Self {
        Self {
            profile,
            account_id: String::new(),
            server_host: String::new(),
            active_proxy_label: String::new(),
            fsm_state: "INIT".into(),
            status_text: "Khởi tạo...".into(),
            paused: false,
            should_exit: false,
            nav: Navigator::default(),
            trade: TradeEngine::default(),
            pending_outbound: Vec::new(),
            initial_sync_sent: false,
            seen_box_synced: false,
            sync_requested: false,
            last_sync_at: 0,
            last_revive_at: 0,
            last_bean_at: 0,
            captcha_queue: Vec::new(),
            last_cap_char_at: 0,
            post_done_stop_at: 0,
        }
    }

    pub fn on_reconnect(&mut self) {
        self.initial_sync_sent = false;
        self.seen_box_synced = false;
        self.sync_requested = false;
        self.post_done_stop_at = 0;
        self.nav.cancel();
        self.trade.clear();
    }

    pub fn set_state(&mut self, state: &str, text: &str) {
        self.fsm_state = state.to_string();
        self.status_text = text.to_string();
    }

    pub fn apply_profile(&mut self, p: GomProfile) {
        let ids_changed = self.profile.settings.target_item_ids != p.settings.target_item_ids
            || self.profile.settings.scan_box != p.settings.scan_box;
        self.profile = p;
        if ids_changed || !self.trade.is_active() {
            self.sync_requested = true;
        }
    }

    pub fn assign_trade(&mut self, a: TradeAssignment, st: &SessionState, world: &Arc<SharedWorld>, now_ms: i64) {
        self.post_done_stop_at = 0;
        if self.trade.sub == crate::bot::trade::TradeSub::VerifyingResult {
            self.pending_outbound.push(OutboundMsg::inventory_synced(
                st, &self.profile, world, false, false, "trade_preempt_sync",
            ));
        }
        self.trade.assign(a, now_ms);
    }

    pub fn handle_post_trade(&mut self, action: &str, now_ms: i64) {
        match action {
            "done_stop" | "sleep" => {
                self.set_state("DONE", "Hoàn tất — đóng tab");
                self.post_done_stop_at = now_ms + 700;
            }
            "stay_for_next" => {
                self.set_state("WAITING_NEXT", "Đợi lượt GD kế tiếp...");
            }
            _ => {
                self.set_state("STANDBY", "Sẵn sàng gom vật phẩm");
            }
        }
    }

    pub fn request_sync_inventory(&mut self) {
        self.sync_requested = true;
    }

    pub fn submit_captcha_answer(&mut self, ans: String) {
        self.captcha_queue = ans.trim().chars().collect();
    }

    pub fn has_pending_captcha_chars(&self) -> bool {
        !self.captcha_queue.is_empty()
    }

    pub fn tick(
        &mut self,
        st: &mut SessionState,
        world: &Arc<SharedWorld>,
        graph: &Arc<MapGraph>,
        now_ms: i64,
    ) -> Vec<Packet> {
        let mut pkts = Vec::new();
        if self.post_done_stop_at > 0 && now_ms >= self.post_done_stop_at {
            self.should_exit = true;
            return pkts;
        }

        // 1. Critical(0): Captcha trả lời từng ký tự
        if !self.captcha_queue.is_empty() && now_ms - self.last_cap_char_at >= 220 {
            self.last_cap_char_at = now_ms;
            let ch = self.captcha_queue.remove(0);
            pkts.push(tx::mob_captcha_char(ch));
            self.set_state("CAPTCHA", "Đang nhập mã Captcha...");
            return pkts;
        }

        if self.paused {
            self.set_state("PAUSED", "Đang tạm dừng");
            return pkts;
        }

        // 2. Survival(20): Chết -> về nhà miễn phí; HP thấp -> ăn đậu nếu còn
        if st.is_die || st.hp <= 0 {
            if now_ms - self.last_revive_at >= 2000 {
                self.last_revive_at = now_ms;
                pkts.push(tx::return_town_from_dead());
            }
            self.set_state("REVIVE", "Về nhà hồi sinh miễn phí...");
            return pkts;
        }
        if st.hp_max > 0 && st.hp * 100 / st.hp_max < 25 && now_ms - self.last_bean_at >= 4000 {
            if let Some(slot) = st.bag.iter().flatten().find(|it| matches!(it.template_id, 13 | 60..=65 | 352 | 523 | 595)) {
                self.last_bean_at = now_ms;
                pkts.push(tx::use_item(0, 1, slot.index_ui, slot.template_id));
            }
        }

        // 3. Đồng bộ túi + rương sau khi đã nhận đủ cmd -36 (túi) & cmd -35 (rương, hoặc quá 3s sau khi vào world)
        if st.char_id > 0 && !st.is_loading_map {
            let box_ready = st.box_synced || (st.world_entered_ms > 0 && now_ms - st.world_entered_ms >= 3000);
            let need_initial = !self.initial_sync_sent && st.bag_synced && box_ready;
            let late_box = self.initial_sync_sent && !self.seen_box_synced && st.box_synced;
            if late_box {
                self.seen_box_synced = true;
                self.sync_requested = true;
            }
            if need_initial || (self.sync_requested && now_ms - self.last_sync_at >= 1200) {
                self.initial_sync_sent = true;
                if st.box_synced {
                    self.seen_box_synced = true;
                }
                self.sync_requested = false;
                self.last_sync_at = now_ms;
                let (bag_qty, _) = count_matched(&st.bag, &self.profile.settings.target_item_ids);
                let (box_qty, _) = count_matched(&st.box_items, &self.profile.settings.target_item_ids);
                let bag_free = count_free_slots(&st.bag);
                let blocked = !self.profile.is_receiver()
                    && self.profile.settings.scan_box
                    && bag_qty == 0
                    && box_qty > 0
                    && bag_free == 0;
                self.pending_outbound.push(OutboundMsg::inventory_synced(
                    st,
                    &self.profile,
                    world,
                    false,
                    blocked,
                    if need_initial { "initial_sync" } else { "resync" },
                ));
            }
        }

        // 4. Task(80): Chạy TradeEngine gom đồ 1-1
        let mut out_msgs = Vec::new();
        self.trade.tick(st, &self.profile, &mut self.nav, graph, world, now_ms, &mut pkts, &mut out_msgs);
        self.pending_outbound.extend(out_msgs);

        if self.trade.is_active() {
            self.fsm_state = self.trade.fsm_tag().to_string();
            self.status_text = self.trade.status.clone();
            return pkts;
        }

        // 5. Idle(100): Acc Nhận đứng chờ ở điểm hẹn (hạ cánh xuống mặt đất nếu vừa đổi khu); Acc Chuyển chờ QLTK phân phiên
        if self.profile.is_receiver() {
            let meet_map = self.profile.settings.meet_map_id;
            if st.map_id != meet_map && st.char_id > 0 {
                if !self.nav.is_busy() || self.nav.target_map != Some(meet_map) {
                    self.nav.goto(meet_map, st.map_id);
                }
                pkts.extend(self.nav.tick(st, graph, world, now_ms));
                self.set_state("MEET_NAV", &format!("Di chuyển tới điểm hẹn M{}", meet_map));
            } else {
                self.trade.ensure_grounded_idle(st, now_ms, &mut pkts);
                self.set_state("STANDBY", &format!("Đứng kho chờ gom (CharID #{})", st.char_id));
            }
        } else {
            self.trade.ensure_grounded_idle(st, now_ms, &mut pkts);
            let (bq, _) = count_matched(&st.bag, &self.profile.settings.target_item_ids);
            let (xq, _) = count_matched(&st.box_items, &self.profile.settings.target_item_ids);
            self.set_state("QUEUE_WAIT", &format!("Chờ lượt xả đồ (túi:{} · rương:{})", bq, xq));
        }

        pkts
    }
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::proto::codec::Packet;
    use crate::proto::rx;
    use crate::state::ItemSlot;

    #[test]
    fn initial_sync_waits_for_box_and_resets_on_reconnect() {
        let mut fsm = BotFsm::new(GomProfile::default());
        let world = SharedWorld::load(std::path::Path::new("."));
        let graph = Arc::new(MapGraph::nro_default());
        let mut st = SessionState::default();
        st.char_id = 12345;
        st.hp = 100;
        st.hp_max = 100;
        st.world_entered_ms = 5000;
        st.bag_synced = true;
        st.box_synced = false;

        // At 6000ms (only 1s after entering world, box not yet synced) -> MUST NOT fire initial_sync!
        fsm.tick(&mut st, &world, &graph, 6000);
        assert!(fsm.pending_outbound.is_empty(), "must wait for cmd -35 box sync before initial_sync");

        // Once cmd -35 arrives (box_synced=true) -> MUST emit initial_sync immediately!
        st.box_synced = true;
        st.box_items = vec![Some(ItemSlot { template_id: 457, quantity: 50, index_ui: 0, options: vec![] })];
        fsm.tick(&mut st, &world, &graph, 6200);
        assert_eq!(fsm.pending_outbound.len(), 1);
        match &fsm.pending_outbound[0] {
            OutboundMsg::InventorySynced { box_matched_qty, .. } => assert_eq!(*box_matched_qty, 50),
            other => panic!("expected InventorySynced, got {:?}", other),
        }

        // Reconnect resets initial_sync_sent so next login syncs fresh inventory
        fsm.pending_outbound.clear();
        fsm.on_reconnect();
        fsm.tick(&mut st, &world, &graph, 9000);
        assert_eq!(fsm.pending_outbound.len(), 1);
    }

    #[test]
    fn rx_cmd_minus35_action2_updates_and_clears_box_slot() {
        let world = SharedWorld::load(std::path::Path::new("."));
        let mut st = SessionState::default();
        st.box_items = vec![Some(ItemSlot { template_id: 457, quantity: 10, index_ui: 0, options: vec![] })];

        // act=2, idx=0, qty=4 -> updates quantity to 4
        let pkt_upd = Packet { cmd: -35, data: vec![2, 0, 0, 0, 0, 4] };
        let _ = rx::handle_packet(&pkt_upd, &mut st, &world, 1000);
        assert_eq!(st.box_items[0].as_ref().unwrap().quantity, 4);

        // act=2, idx=0, qty=0 -> clears slot to None
        let pkt_clr = Packet { cmd: -35, data: vec![2, 0, 0, 0, 0, 0] };
        let _ = rx::handle_packet(&pkt_clr, &mut st, &world, 1100);
        assert!(st.box_items[0].is_none());
    }

    #[test]
    fn assign_trade_flushes_inventory_sync_when_preempting_verifying_result() {
        let mut fsm = BotFsm::new(GomProfile { role: "receiver".into(), ..Default::default() });
        let world = SharedWorld::load(std::path::Path::new("."));
        let mut st = SessionState::default();
        st.char_id = 888001;
        st.bag = vec![None, None, None];
        fsm.trade.sub = crate::bot::trade::TradeSub::VerifyingResult;
        fsm.assign_trade(
            TradeAssignment { session_id: "s_next".into(), role: "receiver".into(), partner_char_id: 999001, ..Default::default() },
            &st,
            &world,
            5000,
        );
        assert!(fsm.pending_outbound.iter().any(|m| matches!(m, OutboundMsg::InventorySynced { reason, .. } if reason == "trade_preempt_sync")));
    }

    #[test]
    fn me_load_all_sets_bag_and_box_synced_for_immediate_initial_sync() {
        use crate::proto::codec::Writer;
        let world = SharedWorld::load(std::path::Path::new("."));
        let graph = Arc::new(MapGraph::nro_default());
        let mut st = SessionState::default();
        st.hp = 100;
        st.hp_max = 100;
        let mut w = Writer::with_capacity(96);
        w.write_i8(0); // sub=0 ME_LOAD_ALL
        w.write_i32(777123); // char_id
        w.write_u8(1); // task_id
        w.write_i8(0); // gender
        w.write_i16(0); // head
        w.write_utf("TestAcc");
        w.write_i8(0); // pk
        w.write_i8(0); // type_pk
        w.write_raw(&10000i64.to_be_bytes()); // power
        w.write_i16(0); // eff5_hp
        w.write_i16(0); // eff5_mp
        w.write_i8(0); // nclass
        w.write_u8(0); // n_sk
        w.write_raw(&0i64.to_be_bytes()); // xu
        w.write_i32(0); // luong_khoa
        w.write_i32(0); // luong
        w.write_u8(0); // body len=0
        w.write_u8(1); // bag len=1 (empty slot)
        w.write_i16(-1);
        w.write_u8(2); // box len=2: slot 0 empty, slot 1 has Thoi Vang (457 x 15)
        w.write_i16(-1);
        w.write_i16(457);
        w.write_i32(15);
        w.write_utf("");
        w.write_utf("");
        w.write_u8(0);
        let pkt = Packet { cmd: -30, data: w.into_bytes() };
        let _ = rx::handle_packet(&pkt, &mut st, &world, 1000);
        assert!(st.bag_synced && st.box_synced, "ME_LOAD_ALL must mark both bag_synced and box_synced");
        let mut fsm = BotFsm::new(GomProfile::default());
        fsm.tick(&mut st, &world, &graph, 1200);
        assert_eq!(fsm.pending_outbound.len(), 1);
        match &fsm.pending_outbound[0] {
            OutboundMsg::InventorySynced { box_matched_qty, bag_free, .. } => {
                assert_eq!(*box_matched_qty, 15);
                assert_eq!(*bag_free, 1);
            }
            other => panic!("expected InventorySynced, got {:?}", other),
        }
    }
}
