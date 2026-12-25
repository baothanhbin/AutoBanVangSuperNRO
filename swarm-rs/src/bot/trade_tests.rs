use super::*;
use crate::state::{ItemSlot, NpcState, OtherCharState};
use crate::world::shared::{MapGrid, T_TOP};

fn make_flat_grid(tmw: u16, tmh: u16, floor_row: u16) -> (Arc<MapGrid>, Vec<i32>) {
    let total = (tmw as usize) * (tmh as usize);
    let grid = Arc::new(MapGrid { tmw, tmh, maps: vec![0; total] });
    let mut types = vec![0i32; total];
    for x in 0..tmw as usize {
        types[(floor_row as usize) * (tmw as usize) + x] = T_TOP;
    }
    (grid, types)
}

#[test]
fn strict_char_id_rejects_zero_and_mismatch() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s1".into(),
        role: "receiver".into(),
        partner_char_id: 777001,
        partner_char_name: "SenderA".into(),
        target_item_ids: vec![457, 14],
        ..Default::default()
    }, 1000);
    assert!(eng.should_accept_invite(777001));
    assert!(!eng.should_accept_invite(777002));
    assert!(!eng.should_accept_invite(0));
}

#[test]
fn rejects_assign_without_partner_char_id() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s2".into(),
        partner_char_id: 0,
        partner_char_name: "OnlyName".into(),
        ..Default::default()
    }, 1000);
    assert!(!eng.is_active());
}

#[test]
fn verify_partner_offer_rejects_unlisted_item() {
    assert!(verify_partner_offer_multi(&[457, 14], &[(457, 5), (14, 1)]).is_ok());
    assert!(verify_partner_offer_multi(&[457, 14], &[(457, 5), (999, 1)]).is_err());
    assert!(verify_partner_offer_multi(&[457], &[]).is_err());
}

#[test]
fn ignores_stale_closed_event_before_panel_opens() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s3".into(),
        role: "giver".into(),
        partner_char_id: 555001,
        meet_map_id: MAP_DAO_KAME,
        ..Default::default()
    }, 1000);
    let mut st = SessionState::default();
    st.map_id = 1;
    st.trade.closed_event = true;
    let profile = GomProfile::default();
    let mut nav = Navigator::default();
    let graph = Arc::new(MapGraph::nro_default());
    let world = SharedWorld::load(std::path::Path::new("."));
    let mut pkts = Vec::new();
    let mut out = Vec::new();
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 1200, &mut pkts, &mut out);
    assert_eq!(eng.sub, TradeSub::NavMeetMap);
    assert!(!st.trade.closed_event);
}

#[test]
fn receiver_does_not_lock_before_partner_locks_valid_items() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s4".into(),
        role: "receiver".into(),
        partner_char_id: 666001,
        target_item_ids: vec![457],
        ..Default::default()
    }, 1000);
    let mut st = SessionState::default();
    st.trade.open = true;
    st.trade.partner_id = 666001;
    let profile = GomProfile { role: "receiver".into(), ..Default::default() };
    let mut nav = Navigator::default();
    let graph = Arc::new(MapGraph::nro_default());
    let world = SharedWorld::load(std::path::Path::new("."));
    let mut pkts = Vec::new();
    let mut out = Vec::new();
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 1100, &mut pkts, &mut out);
    assert_eq!(eng.sub, TradeSub::WaitLockAndVerify);
    pkts.clear();
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 2100, &mut pkts, &mut out);
    assert!(pkts.is_empty(), "receiver must wait for partner lock before sending lock");
    st.trade.friend_locked = true;
    st.trade.friend_items = vec![(999, 1)];
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 2200, &mut pkts, &mut out);
    assert!(!eng.is_active(), "receiver must abort on unlisted item before locking");
    assert!(!pkts.is_empty() && pkts[0].cmd == -86 && pkts[0].data[0] == 3);
}

#[test]
fn put_item_sends_zero_wire_qty_for_non_stackable_and_full_qty_for_stackable() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s5".into(),
        role: "giver".into(),
        partner_char_id: 777001,
        target_item_ids: vec![14, 457],
        max_slots: 8,
        ..Default::default()
    }, 1000);
    let mut st = SessionState::default();
    st.trade.open = true;
    st.trade.partner_id = 777001;
    st.bag = vec![
        Some(ItemSlot { template_id: 14, quantity: 1, index_ui: 0, options: vec![] }),
        Some(ItemSlot { template_id: 457, quantity: 50, index_ui: 1, options: vec![] }),
    ];
    let profile = GomProfile::default();
    let mut nav = Navigator::default();
    let graph = Arc::new(MapGraph::nro_default());
    let world = SharedWorld::load(std::path::Path::new("."));
    let mut pkts = Vec::new();
    let mut out = Vec::new();
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 1500, &mut pkts, &mut out);
    assert_eq!(pkts.len(), 1);
    assert_eq!(pkts[0].cmd, -86);
    assert_eq!(pkts[0].data[0], 2);
    assert_eq!(pkts[0].data[1], 0);
    let q0 = i32::from_be_bytes([pkts[0].data[2], pkts[0].data[3], pkts[0].data[4], pkts[0].data[5]]);
    assert_eq!(q0, 0);

    pkts.clear();
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 1900, &mut pkts, &mut out);
    assert_eq!(pkts.len(), 1);
    let q1 = i32::from_be_bytes([pkts[0].data[2], pkts[0].data[3], pkts[0].data[4], pkts[0].data[5]]);
    assert_eq!(q1, 50);
}

#[test]
fn regression_lands_from_sky_cy5_after_zone_change_and_invites_partner() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s_land".into(),
        role: "giver".into(),
        partner_char_id: 900001,
        partner_char_name: "KhoA".into(),
        target_item_ids: vec![457],
        meet_map_id: MAP_DAO_KAME,
        meet_zone_id: 5,
        ..Default::default()
    }, 1000);
    let (grid, types) = make_flat_grid(40, 16, 14); // floor at y = 14*24 = 336
    let mut st = SessionState::default();
    st.char_id = 800001;
    st.map_id = MAP_DAO_KAME;
    st.zone_id = 5;
    st.map_entered_ms = 1000;
    st.cx = 300;
    st.cy = 5; // TeaMobi zone-change sky spawn!
    st.map_grid = Some(grid);
    st.tile_types = types;
    st.others.push(OtherCharState {
        char_id: 900001,
        clan_id: -1,
        name: "KhoA".into(),
        gender: 0,
        type_pk: 0,
        hp: 100,
        max_hp: 100,
        x: 320,
        y: 336,
        is_die: false,
    });

    let profile = GomProfile::default();
    let mut nav = Navigator::default();
    let graph = Arc::new(MapGraph::nro_default());
    let world = SharedWorld::load(std::path::Path::new("."));
    let mut invited = false;
    for step in 0..30 {
        let now = 1500 + step * 200;
        let mut pkts = Vec::new();
        let mut out = Vec::new();
        eng.tick(&mut st, &profile, &mut nav, &graph, &world, now, &mut pkts, &mut out);
        if pkts.iter().any(|p| p.cmd == -86 && p.data.first() == Some(&0)) {
            invited = true;
            break;
        }
    }
    assert_eq!(st.cy, 336, "giver must descend cleanly from cy=5 to ground y=336");
    assert!(invited, "giver must reach partner and send giaodich(0) instead of hanging in sky");
}

#[test]
fn regression_giver_does_not_deadlock_if_partner_hovers_above_floor() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s_hover".into(),
        role: "giver".into(),
        partner_char_id: 900002,
        target_item_ids: vec![457],
        meet_map_id: MAP_DAO_KAME,
        meet_zone_id: 5,
        ..Default::default()
    }, 1000);
    let (grid, types) = make_flat_grid(40, 16, 14); // floor y=336
    let mut st = SessionState::default();
    st.char_id = 800002;
    st.map_id = MAP_DAO_KAME;
    st.zone_id = 5;
    st.map_entered_ms = 500;
    st.cx = 300;
    st.cy = 336;
    st.map_grid = Some(grid);
    st.tile_types = types;
    st.others.push(OtherCharState {
        char_id: 900002,
        clan_id: -1,
        name: "HoverKho".into(),
        gender: 0,
        type_pk: 0,
        hp: 100,
        max_hp: 100,
        x: 310,
        y: 120, // hovering > 40px above floor!
        is_die: false,
    });

    let profile = GomProfile::default();
    let mut nav = Navigator::default();
    let graph = Arc::new(MapGraph::nro_default());
    let world = SharedWorld::load(std::path::Path::new("."));
    let mut invited = false;
    for step in 0..45 {
        let now = 1500 + step * 250;
        let mut pkts = Vec::new();
        let mut out = Vec::new();
        eng.tick(&mut st, &profile, &mut nav, &graph, &world, now, &mut pkts, &mut out);
        if pkts.iter().any(|p| p.cmd == -86 && p.data.first() == Some(&0)) {
            invited = true;
            break;
        }
    }
    assert!(invited, "must converge and invite even if partner hovers above floor instead of 100s timeout");
}

#[test]
fn regression_prep_home_approaches_npc3_opens_chest_and_withdraws_nonzero_slot() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s_chest".into(),
        role: "giver".into(),
        partner_char_id: 900003,
        target_item_ids: vec![457],
        meet_map_id: MAP_DAO_KAME,
        pre_action: "withdraw_items".into(),
        ..Default::default()
    }, 1000);
    let (grid, types) = make_flat_grid(30, 16, 14);
    let mut st = SessionState::default();
    st.char_id = 800003;
    st.gender = 0;
    st.map_id = 21; // Nhà Gôhan
    st.map_entered_ms = 500;
    st.cx = 60;
    st.cy = 336;
    st.map_grid = Some(grid);
    st.tile_types = types;
    st.npcs.push(NpcState { template_id: 3, status: 1, x: 240, y: 336 });
    st.bag = vec![None, None, None];
    // Target item at box slot index 2 (NOT slot 0!)
    st.box_items = vec![
        Some(ItemSlot { template_id: 12, quantity: 1, index_ui: 0, options: vec![] }),
        None,
        Some(ItemSlot { template_id: 457, quantity: 99, index_ui: 0, options: vec![] }), // even with bad index_ui=0!
    ];

    let profile = GomProfile::default();
    let mut nav = Navigator::default();
    let graph = Arc::new(MapGraph::nro_default());
    let world = SharedWorld::load(std::path::Path::new("."));
    let mut opened_npc3 = false;
    let mut withdrew_slot2 = false;
    for step in 0..20 {
        let now = 1500 + step * 350;
        let mut pkts = Vec::new();
        let mut out = Vec::new();
        eng.tick(&mut st, &profile, &mut nav, &graph, &world, now, &mut pkts, &mut out);
        for p in &pkts {
            if p.cmd == 33 && p.data == 3i16.to_be_bytes() {
                opened_npc3 = true;
            }
            if p.cmd == -40 && p.data == vec![0, 2] {
                withdrew_slot2 = true;
                // Simulate server moving item from box[2] to bag[0]
                st.bag[0] = st.box_items[2].take();
            }
        }
        if withdrew_slot2 && eng.sub == TradeSub::NavMeetMap {
            break;
        }
    }
    assert!(opened_npc3, "must approach NPC 3 (Rương đồ) and send open_menu(3)");
    assert!(withdrew_slot2, "must withdraw true array slot 2 via get_item(0, 2)");
    assert_eq!(eng.sub, TradeSub::NavMeetMap, "must proceed to meet map once withdrawn into bag");
}

#[test]
fn regression_delays_zone_switch_after_capsule_until_grounded_and_settled() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s_cap_zone".into(),
        role: "giver".into(),
        partner_char_id: 900010,
        target_item_ids: vec![457],
        meet_map_id: MAP_DAO_KAME,
        meet_zone_id: 7,
        is_zone_picker: false,
        ..Default::default()
    }, 5000);
    let (grid, types) = make_flat_grid(40, 16, 14); // floor y=336
    let mut st = SessionState::default();
    st.char_id = 800010;
    st.map_id = MAP_DAO_KAME;
    st.zone_id = 0; // Capsule landed in K0, needs K7
    st.map_entered_ms = 5000;
    st.cx = 300;
    st.cy = 5; // sky spawn right after Capsule
    st.map_grid = Some(grid);
    st.tile_types = types;

    let profile = GomProfile::default();
    let mut nav = Navigator::default();
    let graph = Arc::new(MapGraph::nro_default());
    let world = SharedWorld::load(std::path::Path::new("."));

    let mut first_zone_pkt_ms = 0i64;
    for step in 0..30 {
        let now = 5100 + step * 200;
        let mut pkts = Vec::new();
        let mut out = Vec::new();
        eng.tick(&mut st, &profile, &mut nav, &graph, &world, now, &mut pkts, &mut out);
        if pkts.iter().any(|p| p.cmd == 21) {
            first_zone_pkt_ms = now;
            assert_eq!(st.cy, 336, "must be grounded before sending request_change_zone");
            break;
        }
    }
    assert!(
        first_zone_pkt_ms >= 5000 + 2400,
        "must wait >= 2400ms after Capsule map entry before switching zone, got {}",
        first_zone_pkt_ms - 5000
    );
}

#[test]
fn regression_recovers_from_ghost_zone_when_partner_missing_20s() {
    let mut eng = TradeEngine::default();
    eng.assign(TradeAssignment {
        session_id: "s_ghost".into(),
        role: "giver".into(),
        partner_char_id: 900011,
        target_item_ids: vec![457],
        meet_map_id: MAP_DAO_KAME,
        meet_zone_id: 7,
        is_zone_picker: false,
        ..Default::default()
    }, 1000);
    let (grid, types) = make_flat_grid(40, 16, 14);
    let mut st = SessionState::default();
    st.char_id = 800011;
    st.map_id = MAP_DAO_KAME;
    st.zone_id = 7; // Already in partner's locked K7, but st.others is empty (ghost map lag)
    st.map_entered_ms = 1000;
    st.cx = 300;
    st.cy = 336;
    st.map_grid = Some(grid);
    st.tile_types = types;

    let profile = GomProfile::default();
    let mut nav = Navigator::default();
    let graph = Arc::new(MapGraph::nro_default());
    let world = SharedWorld::load(std::path::Path::new("."));

    // Enter FindOrJoinZone -> ApproachPartner
    let mut pkts = Vec::new();
    let mut out = Vec::new();
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 1500, &mut pkts, &mut out);
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 1700, &mut pkts, &mut out);
    assert_eq!(eng.sub, TradeSub::ApproachPartner);

    // At +15s: still waiting, no false MeetZoneFailed
    out.clear();
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 16_700, &mut pkts, &mut out);
    assert!(out.is_empty());

    // At +20.5s: triggers MeetZoneFailed to recover from lagged empty zone
    out.clear();
    eng.tick(&mut st, &profile, &mut nav, &graph, &world, 22_200, &mut pkts, &mut out);
    assert!(
        out.iter().any(|m| matches!(m, OutboundMsg::MeetZoneFailed { meet_zone_id: 7, .. })),
        "must emit MeetZoneFailed after 20s without seeing partner in partner's locked zone"
    );
    assert_eq!(eng.sub, TradeSub::FindOrJoinZone);
}
