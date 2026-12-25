use std::sync::Arc;
use std::time::{Duration, Instant};

use tokio::sync::oneshot;
use tokio::time::sleep;

use crate::bot::fsm::BotFsm;
use crate::bot::profile::FarmProfile;
use crate::ipc::HubBridge;
use crate::proto::{rx, tx};
use crate::proxy::random_session_id;
pub use crate::session_conn::{
    apply_server_cmd, connect_backoff_duration, wait_world_warmup,
    ActiveSessionGuard, LiveConn, ServerEndpoint, SessionConfig, SessionOutcome,
};
use crate::state::{ScreenPhase, SessionState};
use crate::text::{
    classify_create_char_dialog, generate_clean_char_name, CreateCharDialogAction, HAIR_IDS,
};
use crate::world::graph::MapGraph;
use crate::world::shared::SharedWorld;

/// Bench / probe helper: connect -> login -> optional KYC -> optional CreateChar -> hold in world.
pub async fn run_to_world(cfg: &SessionConfig, world: Arc<SharedWorld>, verbose: bool) -> SessionOutcome {
    let graph = Arc::new(MapGraph::nro_default());
    let prof = FarmProfile::default();
    run_session_inner(cfg, world, graph, prof, None, verbose, false).await
}

/// Full 24/7 farming session: login + KYC + CreateChar + BotFsm + QLTK Hub IPC bridge.
pub async fn run_farm_session(
    cfg: &SessionConfig,
    world: Arc<SharedWorld>,
    graph: Arc<MapGraph>,
    profile: FarmProfile,
    stop_rx: Option<oneshot::Receiver<()>>,
    verbose: bool,
) -> SessionOutcome {
    run_session_inner(cfg, world, graph, profile, stop_rx, verbose, true).await
}

async fn run_session_inner(
    cfg: &SessionConfig,
    world: Arc<SharedWorld>,
    graph: Arc<MapGraph>,
    profile: FarmProfile,
    mut stop_rx: Option<oneshot::Receiver<()>>,
    verbose: bool,
    farm_enabled: bool,
) -> SessionOutcome {
    let (_session_guard, session_rank) = ActiveSessionGuard::acquire();
    let start_epoch = Instant::now();
    let now_ms = || start_epoch.elapsed().as_millis() as i64;

    if session_rank > 1 && !wait_world_warmup(&world, &mut stop_rx).await {
        return SessionOutcome::StoppedByControl;
    }

    let role_str = profile.normalized_role().to_string();
    let mut bridge = if cfg.hub_port > 0 {
        Some(HubBridge::connect(cfg.hub_port, cfg.account_id.clone(), cfg.cred.username.clone(), role_str))
    } else {
        None
    };

    let mut fsm = BotFsm::new(profile);
    fsm.account_id = cfg.account_id.clone();
    fsm.server_host = cfg.server.host.clone();

    let mut sticky_sid = if cfg.base_proxy.is_sticky_template() {
        random_session_id()
    } else {
        String::new()
    };

    let mut created_new = false;
    let mut kyc_filled = false;
    let mut create_attempts: u32 = 0;
    let mut conn_err_streak: u32 = 0;
    let mut last_login_hb_at = Instant::now() - Duration::from_secs(30);
    let max_attempts: u32 = if farm_enabled && cfg.farm_max_secs == 0 { u32::MAX } else { 8 };
    let mut attempt: u32 = 0;

    while attempt < max_attempts {
        attempt += 1;
        if let Some(rx_s) = stop_rx.as_mut() {
            if rx_s.try_recv().is_ok() {
                return SessionOutcome::StoppedByControl;
            }
        }
        if farm_enabled && cfg.farm_max_secs > 0 && start_epoch.elapsed().as_secs() >= cfg.farm_max_secs {
            return SessionOutcome::StoppedByControl;
        }

        let active_proxy = if sticky_sid.is_empty() {
            cfg.base_proxy.clone()
        } else {
            cfg.base_proxy.with_session_id(&sticky_sid)
        };
        fsm.active_proxy_label = active_proxy.masked_label();
        fsm.set_state("CONNECTING", &format!("Kết nối {}:{}...", cfg.server.host, cfg.server.port));
        if last_login_hb_at.elapsed() >= Duration::from_secs(10) {
            last_login_hb_at = Instant::now();
            if let Some(b) = bridge.as_ref() {
                b.send_telemetry(&SessionState::default(), &fsm, &world, now_ms());
            }
        }

        let mut conn = match LiveConn::connect_and_handshake(&active_proxy, &cfg.server, &world.info_blob).await {
            Ok(c) => {
                conn_err_streak = 0;
                c
            }
            Err(e) => {
                if verbose {
                    println!("[{}] connect err: {}", cfg.cred.username, e);
                }
                if cfg.base_proxy.is_sticky_template() {
                    sticky_sid = random_session_id();
                }
                let wait_dur = connect_backoff_duration(conn_err_streak);
                conn_err_streak = conn_err_streak.saturating_add(1);
                if last_login_hb_at.elapsed() >= Duration::from_secs(10) {
                    last_login_hb_at = Instant::now();
                    let short = format!("Chờ proxy ({}, thử lại {}s)", e.kind(), wait_dur.as_secs());
                    fsm.set_state("CONNECTING", &short);
                    if let Some(b) = bridge.as_ref() {
                        b.send_telemetry(&SessionState::default(), &fsm, &world, now_ms());
                    }
                }
                sleep(wait_dur).await;
                continue;
            }
        };

        let mut st = SessionState::default();
        fsm.on_reconnect();
        st.phase = ScreenPhase::Handshake;
        st.key_ready = true;
        let connected_at = Instant::now();
        let mut last_rx_at = Instant::now();
        let mut login_sent = false;
        let mut kyc_sent_at: Option<Instant> = None;
        let mut create_sent_at: Option<Instant> = None;
        let mut choose_sent = false;
        let mut need_reconnect_delay: Option<Duration> = None;
        let mut rotate_sticky_on_reconnect = false;
        let mut last_tick_at = Instant::now();
        let mut last_tele_at = Instant::now();
        let mut last_log_at = Instant::now();
        let mut last_map_id: u16 = u16::MAX;
        let mut world_entered_at: Option<Instant> = None;
        let mut last_cap_send_ms: i64 = 0;
        let mut cap_retries: u8 = 0;
        let mut last_cap_len: usize = 0;

        loop {
            if let Some(rx_s) = stop_rx.as_mut() {
                if rx_s.try_recv().is_ok() {
                    conn.shutdown().await;
                    return SessionOutcome::StoppedByControl;
                }
            }
            if farm_enabled && cfg.farm_max_secs > 0 && start_epoch.elapsed().as_secs() >= cfg.farm_max_secs {
                let out = SessionOutcome::InWorld {
                    char_name: st.char_name.clone(),
                    gender: st.gender,
                    map_id: st.map_id,
                    zone_id: st.zone_id,
                    power: st.power,
                    task_id: st.task.task_id,
                    task_index: st.task.index,
                    created_new,
                    kyc_filled,
                };
                conn.shutdown().await;
                return out;
            }

            if let Some(b) = bridge.as_mut() {
                let mut cmds = Vec::new();
                while let Some(cmd) = b.try_recv() {
                    cmds.push(cmd);
                }
                let mut cmd_pkts = Vec::new();
                let tms = now_ms();
                for cmd in cmds {
                    if matches!(&cmd, crate::ipc::HubCommand::ConfigSync(_)) {
                        last_cap_send_ms = 0;
                        cap_retries = 0;
                    }
                    if apply_server_cmd(cmd, &mut fsm, &mut st, &world, tms, &mut cmd_pkts) {
                        conn.shutdown().await;
                        return SessionOutcome::StoppedByControl;
                    }
                }
                if !cmd_pkts.is_empty() && conn.send_all(&cmd_pkts).await.is_err() {
                    need_reconnect_delay = Some(Duration::from_secs(4));
                    break;
                }
            }

            let mut wake_fast = false;
            match conn.recv_timeout(Duration::from_millis(10)).await {
                Ok(Some(pkt)) => {
                    last_rx_at = Instant::now();
                    if matches!(pkt.cmd, -12 | 68 | -9 | -13 | -1 | -116 | 42) {
                        wake_fast = true;
                    }
                    let replies = rx::handle_packet(&pkt, &mut st, &world, now_ms());
                    if !replies.is_empty() && conn.send_all(&replies).await.is_err() {
                        need_reconnect_delay = Some(Duration::from_secs(4));
                        break;
                    }
                    for _ in 0..32 {
                        match conn.recv_timeout(Duration::from_millis(1)).await {
                            Ok(Some(p2)) => {
                                last_rx_at = Instant::now();
                                if matches!(p2.cmd, -12 | 68 | -9 | -13 | -1 | -116 | 42) {
                                    wake_fast = true;
                                }
                                let r2 = rx::handle_packet(&p2, &mut st, &world, now_ms());
                                if !r2.is_empty() && conn.send_all(&r2).await.is_err() {
                                    need_reconnect_delay = Some(Duration::from_secs(4));
                                    break;
                                }
                            }
                            Ok(None) => break,
                            Err(_) => {
                                need_reconnect_delay = Some(Duration::from_secs(5));
                                break;
                            }
                        }
                    }
                    if need_reconnect_delay.is_some() {
                        break;
                    }
                }
                Ok(None) => {}
                Err(e) => {
                    if verbose {
                        println!("[{}] socket closed: {}", cfg.cred.username, e);
                    }
                    need_reconnect_delay = Some(Duration::from_secs(if kyc_sent_at.is_some() { 7 } else { 5 }));
                    break;
                }
            }

            if st.phase != ScreenPhase::InWorld && last_rx_at.elapsed() >= Duration::from_secs(18) {
                rotate_sticky_on_reconnect = true;
                need_reconnect_delay = Some(Duration::from_secs(2));
                break;
            }

            if !login_sent && (st.client_info_ok || connected_at.elapsed() >= Duration::from_secs(3)) {
                if conn.send(&tx::login(&cfg.cred.username, &cfg.cred.password)).await.is_err() {
                    need_reconnect_delay = Some(Duration::from_secs(4));
                    break;
                }
                login_sent = true;
                st.phase = ScreenPhase::LoggingIn;
            }

            if st.phase != ScreenPhase::InWorld {
                let dialogs: Vec<String> = st.pending_dialog_queue.drain(..).collect();
                let infos: Vec<String> = st.pending_info_queue.drain(..).collect();
                for notice in dialogs.into_iter().chain(infos.into_iter().filter(|s| {
                    let fi = crate::text::fold_vi(s);
                    fi.contains("baotri") || fi.contains("tamkhoa") || fi.contains("xincho") || fi.contains("vuilongcho")
                })) {
                    let f = crate::text::fold_vi(&notice);
                    if st.phase == ScreenPhase::RegisterKyc && kyc_sent_at.is_some() {
                        continue;
                    }
                    if f.contains("tamkhoa") {
                        let raw_n = crate::text::extract_first_number(&f).unwrap_or(5);
                        let wait_s = if f.contains("gio") || f.contains("tieng") {
                            (raw_n * 3600 + 30).clamp(60, 7200)
                        } else if f.contains("phut") {
                            (raw_n * 60 + 15).clamp(30, 7200)
                        } else {
                            (raw_n + 5).clamp(15, 600)
                        } as u64;
                        fsm.set_state("COOLDOWN", &format!("Chờ hết tạm khóa {}s", wait_s));
                        if let Some(b) = bridge.as_ref() {
                            b.send_telemetry(&st, &fsm, &world, now_ms());
                            b.send_event_raw("login_status", &notice);
                        }
                        need_reconnect_delay = Some(Duration::from_secs(wait_s));
                        break;
                    }
                    if (f.contains("xincho") || f.contains("vuilongcho") || f.contains("vuilongdoi")) && f.contains("giay") {
                        let wait_s = crate::text::extract_first_number(&f).unwrap_or(15).clamp(5, 60) as u64;
                        need_reconnect_delay = Some(Duration::from_secs(wait_s + 3));
                        break;
                    }
                    match classify_create_char_dialog(&notice) {
                        CreateCharDialogAction::FatalAuth => {
                            fsm.set_state("ERROR", &notice);
                            if let Some(b) = bridge.as_ref() {
                                b.send_telemetry(&st, &fsm, &world, now_ms());
                                b.send_event_raw("fatal_error", &notice);
                            }
                            conn.shutdown().await;
                            return SessionOutcome::FatalAuth(notice);
                        }
                        CreateCharDialogAction::Maintenance => {
                            if let Some(b) = bridge.as_ref() {
                                b.send_event_raw("server_maintenance", &notice);
                            }
                            conn.shutdown().await;
                            return SessionOutcome::Maintenance(notice);
                        }
                        CreateCharDialogAction::IpLimitReopen => {
                            if let Some(b) = bridge.as_ref() {
                                b.send_event_raw("login_status", &notice);
                            }
                            if cfg.base_proxy.is_sticky_template() {
                                rotate_sticky_on_reconnect = true;
                                need_reconnect_delay = Some(Duration::from_secs(6));
                                break;
                            } else {
                                conn.shutdown().await;
                                return SessionOutcome::Error(format!("IP limit: {}", notice));
                            }
                        }
                        CreateCharDialogAction::DataSyncReopen => {
                            need_reconnect_delay = Some(Duration::from_secs(18));
                            break;
                        }
                        CreateCharDialogAction::RetryName => {
                            if st.phase == ScreenPhase::CreateChar {
                                create_sent_at = Some(Instant::now() - Duration::from_secs(33));
                            }
                        }
                        CreateCharDialogAction::Ignore => {}
                    }
                }
                if need_reconnect_delay.is_some() {
                    break;
                }
            }

            match st.phase {
                ScreenPhase::RegisterKyc => {
                    if kyc_sent_at.is_none() {
                        sleep(Duration::from_millis(650)).await;
                        let _ = conn.send(&tx::kyc_char_info()).await;
                        kyc_sent_at = Some(Instant::now());
                        kyc_filled = true;
                    } else if kyc_sent_at.unwrap().elapsed() >= Duration::from_secs(8) {
                        need_reconnect_delay = Some(Duration::from_secs(6));
                        break;
                    }
                }
                ScreenPhase::CreateChar => {
                    let due = create_sent_at.map(|t| t.elapsed() >= Duration::from_secs(35)).unwrap_or(true);
                    if due {
                        create_attempts += 1;
                        if create_attempts > 5 {
                            rotate_sticky_on_reconnect = true;
                            need_reconnect_delay = Some(Duration::from_secs(8));
                            break;
                        }
                        sleep(Duration::from_millis(850)).await;
                        let gender = if (0..=2).contains(&cfg.preferred_gender) {
                            cfg.preferred_gender
                        } else {
                            let h: usize = cfg.cred.username.bytes().map(|b| b as usize).sum();
                            ((h + create_attempts as usize) % 3) as i8
                        };
                        let hair = HAIR_IDS[gender as usize][((create_attempts - 1) % 3) as usize];
                        let cname = generate_clean_char_name(&cfg.char_name_prefix, create_attempts);
                        if conn.send(&tx::create_char(&cname, gender, hair)).await.is_err() {
                            need_reconnect_delay = Some(Duration::from_secs(5));
                            break;
                        }
                        created_new = true;
                        create_sent_at = Some(Instant::now());
                    }
                }
                ScreenPhase::ChooseChar => {
                    if !choose_sent {
                        if let Some((pid, _)) = st.choose_chars.first().cloned() {
                            let _ = conn.send(&tx::finish_update_char(pid)).await;
                            choose_sent = true;
                        }
                    }
                }
                ScreenPhase::InWorld => {
                    if world_entered_at.is_none() {
                        world_entered_at = Some(Instant::now());
                        st.world_entered_ms = now_ms();
                        if cfg.skip_if_exists && !created_new {
                            let out = SessionOutcome::AlreadyHasChar {
                                char_name: st.char_name.clone(),
                                map_id: st.map_id,
                            };
                            conn.shutdown().await;
                            return out;
                        }
                    }
                    if st.map_id != last_map_id && !st.is_loading_map {
                        last_map_id = st.map_id;
                        fsm.nav.on_map_loaded(st.map_id, now_ms());
                        if verbose {
                            println!("[{}] MAP {} '{}' ({},{})", cfg.cred.username, st.map_id, st.map_name, st.cx, st.cy);
                        }
                    }
                    if !farm_enabled {
                        if world_entered_at.unwrap().elapsed().as_secs() >= cfg.hold_in_world_secs {
                            let out = SessionOutcome::InWorld {
                                char_name: st.char_name.clone(),
                                gender: st.gender,
                                map_id: st.map_id,
                                zone_id: st.zone_id,
                                power: st.power,
                                task_id: st.task.task_id,
                                task_index: st.task.index,
                                created_new,
                                kyc_filled,
                            };
                            conn.shutdown().await;
                            return out;
                        }
                        continue;
                    }
                    if wake_fast || last_tick_at.elapsed() >= Duration::from_millis(15) {
                        last_tick_at = Instant::now();
                        let tms = now_ms();
                        let mut pkts = Vec::new();
                        if st.transport_pending {
                            if st.transport_expire_at_ms > 0 && tms >= st.transport_expire_at_ms {
                                st.transport_pending = false;
                                st.transport_sent = false;
                                st.transport_ready_at_ms = 0;
                                st.transport_expire_at_ms = 0;
                            } else if tms >= st.transport_ready_at_ms {
                                st.transport_sent = true;
                                st.transport_ready_at_ms = tms + 2500;
                                pkts.push(tx::transport_now());
                            }
                        }
                        pkts.extend(fsm.tick(&mut st, &world, &graph, tms));
                        if !pkts.is_empty() && conn.send_all(&pkts).await.is_err() {
                            need_reconnect_delay = Some(Duration::from_secs(5));
                            break;
                        }
                        if let Some(b) = bridge.as_ref() {
                            if let Some(cap) = st.captcha.as_ref() {
                                if !cap.png_bytes.is_empty() && !fsm.has_pending_captcha_chars() {
                                    if cap.png_bytes.len() != last_cap_len {
                                        last_cap_len = cap.png_bytes.len();
                                        last_cap_send_ms = 0;
                                        cap_retries = 0;
                                    }
                                    if last_cap_send_ms == 0 || (cap_retries < 6 && tms - last_cap_send_ms >= 8000) {
                                        if last_cap_send_ms > 0 { cap_retries = cap_retries.saturating_add(1); }
                                        last_cap_send_ms = tms;
                                        b.send_captcha(&format!("cap_{}", tms), &cap.png_bytes, &cap.challenge);
                                    }
                                }
                            } else {
                                last_cap_send_ms = 0;
                                cap_retries = 0;
                                last_cap_len = 0;
                            }
                            for ev in fsm.pending_outbound.drain(..) {
                                b.send_outbound(&ev);
                            }
                        } else {
                            st.captcha = None;
                            fsm.pending_outbound.clear();
                        }
                        if fsm.should_exit {
                            conn.shutdown().await;
                            return SessionOutcome::StoppedByControl;
                        }
                    }
                    if last_tele_at.elapsed() >= Duration::from_millis(700) {
                        last_tele_at = Instant::now();
                        if let Some(b) = bridge.as_ref() {
                            b.send_telemetry(&st, &fsm, &world, now_ms());
                        }
                    }
                    if verbose && last_log_at.elapsed() >= Duration::from_secs(4) {
                        last_log_at = Instant::now();
                        println!(
                            "[{}] {} | map={} K{} ({},{}) | SM={} | [{}] {}",
                            cfg.cred.username, st.char_name, st.map_id, st.zone_id, st.cx, st.cy,
                            st.power, fsm.fsm_state, fsm.status_text
                        );
                    }
                }
                _ => {}
            }
        }

        conn.shutdown().await;
        if rotate_sticky_on_reconnect && cfg.base_proxy.is_sticky_template() {
            sticky_sid = random_session_id();
        }
        sleep(need_reconnect_delay.unwrap_or(Duration::from_secs(5))).await;
    }

    SessionOutcome::Error("exhausted attempts".into())
}
