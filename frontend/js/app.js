(() => {
  const api = window.GomApi;
  const rnd = window.GomRender;

  let state = null;
  let settingsHydrated = false;
  let lastServersSig = "";
  let lastProxiesSig = "";
  const selected = new Set();
  const filters = { search: "", role: "all", server: "all", state: "all" };
  let pendingLaunchAction = null; // { type: "batch" } | { type: "ids", ids: [...] }
  let activeLockAccId = "";

  function toast(msg, isErr) {
    const el = document.getElementById("toast");
    el.textContent = msg;
    el.className = "toast" + (isErr ? " err" : "");
    clearTimeout(toast._t);
    toast._t = setTimeout(() => el.classList.add("hidden"), 3200);
  }

  function syncSelects(servers, proxies) {
    const svList = servers || [];
    const pxList = proxies || [];
    const svSig = JSON.stringify(svList.map((s) => [s.id, s.name, s.host, s.port]));
    const pxSig = JSON.stringify(pxList.map((p) => [p.id, p.type, p.raw]));

    if (svSig !== lastServersSig) {
      lastServersSig = svSig;
      const curFilterSv = document.getElementById("filterServer").value;
      const svHtml = `<option value="all">Tất cả Server</option>` + svList.map((s) => `<option value="${rnd.esc(s.id)}">${rnd.esc(s.name)} (${rnd.esc(s.id)})</option>`).join("");
      document.getElementById("filterServer").innerHTML = svHtml;
      document.getElementById("filterServer").value = curFilterSv || "all";

      const impSv = document.getElementById("impServer");
      const prevImpSv = impSv.value;
      impSv.innerHTML = svList.map((s) => `<option value="${rnd.esc(s.id)}">${rnd.esc(s.name)} (${rnd.esc(s.id)})</option>`).join("");
      if (prevImpSv) impSv.value = prevImpSv;

      const customList = document.getElementById("customServerList");
      const official = new Set(["sv1","sv2","sv3","sv4","sv5","sv6","sv7","sv8","sv9","sv10","sv11","sv12","sv13","sv14","sv15","super1","super2","super3","vip2","u1","naga"]);
      const customs = svList.filter((s) => !official.has(s.id));
      customList.innerHTML = customs.map((s) => `<span class="chip">${rnd.esc(s.name)} (${rnd.esc(s.host)}:${Number(s.port) || 0}) <button class="btn btn-danger btn-xs" data-del-sv="${rnd.esc(s.id)}">✕</button></span>`).join("");
      customList.querySelectorAll("[data-del-sv]").forEach((b) => {
        b.onclick = async () => {
          try { await api.deleteServer(b.getAttribute("data-del-sv")); toast("Đã xóa server tùy chỉnh"); } catch (e) { toast(e.message, true); }
        };
      });
    }

    if (pxSig !== lastProxiesSig) {
      lastProxiesSig = pxSig;
      const impPx = document.getElementById("impProxy");
      const prevPx = impPx.value;
      impPx.innerHTML = `<option value="home">Mạng gốc (không Proxy)</option>` + pxList.map((p) => `<option value="${rnd.esc(p.id)}">[${rnd.esc((p.type||"http").toUpperCase())}] ${rnd.esc(p.raw)}</option>`).join("");
      if (prevPx) impPx.value = prevPx;
    }
  }

  function hydrateSettings(cfg) {
    if (!cfg) return;
    const idsText = (cfg.target_item_ids || []).join(", ");
    document.getElementById("quickItemIds").value = idsText;
    document.getElementById("quickScanBox").checked = !!cfg.scan_box;
    document.getElementById("quickAutoStore").checked = !!cfg.auto_store_box;
    document.getElementById("quickStrictLock").checked = !!cfg.strict_char_id_lock;

    document.getElementById("cfgItemIds").value = idsText;
    document.getElementById("cfgMeetMap").value = String(cfg.meet_map_id || 5);
    document.getElementById("cfgMeetZone").value = String(cfg.meet_zone_id ?? -1);
    document.getElementById("cfgTimeout").value = String(cfg.trade_timeout_sec || 100);
    document.getElementById("cfgScanBox").checked = !!cfg.scan_box;
    document.getElementById("cfgAutoStore").checked = !!cfg.auto_store_box;
    document.getElementById("cfgStrictLock").checked = !!cfg.strict_char_id_lock;
    document.getElementById("cfgAutoStopDone").checked = !!cfg.auto_stop_when_done;
    document.getElementById("cfgKeepReceiver").checked = !!cfg.keep_receiver_open;
    document.getElementById("cfgMaxTabs").value = String(cfg.max_tabs || 15);
    document.getElementById("cfgStagger").value = String(cfg.stagger_ms || 1200);
    document.getElementById("cfgSpeed").value = String(cfg.game_speed || 1.5);
    document.getElementById("cfgEco").value = cfg.eco_mode || "maponly";
    document.getElementById("cfgWinW").value = String(cfg.window_width || 380);
    document.getElementById("cfgWinH").value = String(cfg.window_height || 240);
    document.getElementById("cfgFps").value = String(cfg.fps_limit || 20);
    document.getElementById("cfgPrivacy").checked = !!cfg.privacy_mode;
    document.getElementById("cfgCaptchaOn").checked = !!cfg.captcha_auto_solve;
    document.getElementById("cfgCaptchaKey").value = cfg.captcha_api_key || "";
    document.getElementById("cfgCaptchaUrl").value = cfg.captcha_url || "";
    document.getElementById("cfgTeleOn").checked = !!cfg.telegram_enabled;
    document.getElementById("cfgTeleToken").value = cfg.telegram_token || "";
    document.getElementById("cfgTeleChat").value = cfg.telegram_chat_id || "";
  }

  function updateBulkCount() {
    document.getElementById("selectedCount").textContent = selected.size > 0 ? `Đã chọn ${selected.size} tài khoản` : "Chưa chọn acc";
  }

  function applyState(next) {
    state = next;
    rnd.renderSummary(next.summary || {}, next.app_version);
    rnd.renderTradeStrip(next.trade, async (sid) => {
      try { await api.cancelTrade({ session_id: sid }); toast("Đã hủy phiên " + sid); } catch (e) { toast(e.message, true); }
    });
    rnd.renderAccounts(next.rows || [], selected, filters, {
      onToggleSelect: (id, chk) => { if (chk) selected.add(id); else selected.delete(id); updateBulkCount(); },
      onStartOne: (id) => openLaunchModal({ type: "ids", ids: [id] }, "Chọn Chế Độ Chạy Tài Khoản"),
      onStopOne: async (id) => { try { await api.stopAccounts([id]); toast("Đã dừng tài khoản"); } catch (e) { toast(e.message, true); } },
      onDeleteOne: async (id) => {
        if (!confirm("Xóa tài khoản này?")) return;
        try { await api.deleteAccounts([id]); selected.delete(id); updateBulkCount(); toast("Đã xóa"); } catch (e) { toast(e.message, true); }
      },
      onOpenLockChar: (id) => openLockCharModal(id),
    });
    rnd.renderHistory(next.history || []);
    rnd.renderProxies(next.proxies || []);
    rnd.renderLogs(next.logs || [], document.getElementById("logLevelFilter").value);
    syncSelects(next.servers, next.proxies);
    if (!settingsHydrated) {
      settingsHydrated = true;
      hydrateSettings(next.settings);
      rnd.renderPresets(next.presets || [], (ids) => {
        const cur = document.getElementById("quickItemIds").value.trim();
        const merged = cur ? cur + ", " + ids.join(", ") : ids.join(", ");
        document.getElementById("quickItemIds").value = merged;
        document.getElementById("cfgItemIds").value = merged;
      });
    }
  }

  function openLaunchModal(action, title) {
    pendingLaunchAction = action;
    document.getElementById("launchModalTitle").textContent = title;
    document.getElementById("modalLaunchMode").classList.remove("hidden");
  }

  async function executeLaunch(headless) {
    document.getElementById("modalLaunchMode").classList.add("hidden");
    if (!pendingLaunchAction) return;
    try {
      if (pendingLaunchAction.type === "batch") {
        await api.startBatch(headless);
        toast(headless ? "Đã bật Gom Cuốn Chiếu (Ẩn tab Rust IOCP)" : "Đã bật Gom Cuốn Chiếu (Hiện tab .NET 10)");
      } else {
        await api.startAccounts(pendingLaunchAction.ids, headless);
        toast(`Đã khởi chạy ${pendingLaunchAction.ids.length} tài khoản`);
      }
    } catch (e) {
      toast(e.message, true);
    }
    pendingLaunchAction = null;
  }

  function openImportModal(defaultRole) {
    document.getElementById("impRole").value = defaultRole;
    document.getElementById("modalImportTitle").textContent = defaultRole === "receiver" ? "🔒 Thêm Acc Nhận (Kho)" : "📤 Thêm Acc Chuyển (Xả Đồ)";
    document.getElementById("impLockCharWrap").classList.toggle("hidden", defaultRole !== "receiver");
    document.getElementById("impRaw").value = "";
    document.getElementById("impLockCharId").value = "0";
    document.getElementById("modalImport").classList.remove("hidden");
  }

  function openLockCharModal(id) {
    const row = (state && state.rows || []).find((r) => r.account.id === id);
    if (!row) return;
    activeLockAccId = id;
    const liveId = row.runtime.char_id || row.account.char_id || 0;
    document.getElementById("lockCharDesc").textContent = `Acc Nhận: ${row.account.username} · Nhân vật hiện tại: ${row.runtime.char_name || row.account.char_name || "Chưa vào game"} (CharID #${liveId})`;
    document.getElementById("lockCharInput").value = String(row.account.locked_char_id || liveId || 0);
    document.getElementById("modalLockChar").classList.remove("hidden");
  }

  function collectSettings(fromQuick) {
    const base = Object.assign({}, (state && state.settings) || {});
    if (fromQuick) {
      base.target_item_ids_text = document.getElementById("quickItemIds").value;
      base.scan_box = document.getElementById("quickScanBox").checked;
      base.auto_store_box = document.getElementById("quickAutoStore").checked;
      base.strict_char_id_lock = document.getElementById("quickStrictLock").checked;
      return base;
    }
    base.target_item_ids_text = document.getElementById("cfgItemIds").value;
    base.meet_map_id = Number(document.getElementById("cfgMeetMap").value) || 5;
    const zoneRaw = document.getElementById("cfgMeetZone").value.trim();
    base.meet_zone_id = zoneRaw === "" ? -1 : Number(zoneRaw);
    base.trade_timeout_sec = Number(document.getElementById("cfgTimeout").value) || 100;
    base.scan_box = document.getElementById("cfgScanBox").checked;
    base.auto_store_box = document.getElementById("cfgAutoStore").checked;
    base.strict_char_id_lock = document.getElementById("cfgStrictLock").checked;
    base.auto_stop_when_done = document.getElementById("cfgAutoStopDone").checked;
    base.keep_receiver_open = document.getElementById("cfgKeepReceiver").checked;
    base.max_tabs = Number(document.getElementById("cfgMaxTabs").value) || 15;
    base.stagger_ms = Number(document.getElementById("cfgStagger").value) || 1200;
    base.game_speed = Number(document.getElementById("cfgSpeed").value) || 1.5;
    base.eco_mode = document.getElementById("cfgEco").value || "maponly";
    base.window_width = Number(document.getElementById("cfgWinW").value) || 380;
    base.window_height = Number(document.getElementById("cfgWinH").value) || 240;
    base.fps_limit = Number(document.getElementById("cfgFps").value) || 20;
    base.privacy_mode = document.getElementById("cfgPrivacy").checked;
    base.captcha_auto_solve = document.getElementById("cfgCaptchaOn").checked;
    base.captcha_api_key = document.getElementById("cfgCaptchaKey").value.trim();
    base.captcha_url = document.getElementById("cfgCaptchaUrl").value.trim();
    base.telegram_enabled = document.getElementById("cfgTeleOn").checked;
    base.telegram_token = document.getElementById("cfgTeleToken").value.trim();
    base.telegram_chat_id = document.getElementById("cfgTeleChat").value.trim();
    return base;
  }

  function bindEvents() {
    document.querySelectorAll(".nav-btn").forEach((b) => {
      b.onclick = () => {
        document.querySelectorAll(".nav-btn").forEach((x) => x.classList.remove("active"));
        document.querySelectorAll(".tab-panel").forEach((x) => x.classList.remove("active"));
        b.classList.add("active");
        document.getElementById("tab-" + b.getAttribute("data-tab")).classList.add("active");
      };
    });
    document.querySelectorAll("[data-close]").forEach((b) => {
      b.onclick = () => document.getElementById(b.getAttribute("data-close")).classList.add("hidden");
    });

    document.getElementById("impRole").onchange = (e) => {
      document.getElementById("impLockCharWrap").classList.toggle("hidden", e.target.value !== "receiver");
    };
    document.getElementById("btnAddReceiver").onclick = () => openImportModal("receiver");
    document.getElementById("btnAddSender").onclick = () => openImportModal("sender");
    document.getElementById("btnConfirmImport").onclick = async () => {
      try {
        const res = await api.importAccounts({
          raw: document.getElementById("impRaw").value,
          role: document.getElementById("impRole").value,
          default_server: document.getElementById("impServer").value,
          proxy_id: document.getElementById("impProxy").value,
          locked_char_id: Number(document.getElementById("impLockCharId").value) || 0,
        });
        document.getElementById("modalImport").classList.add("hidden");
        toast(`Đã nhập thành công ${res.added} tài khoản`);
      } catch (e) { toast(e.message, true); }
    };

    document.getElementById("btnBatchStart").onclick = () => openLaunchModal({ type: "batch" }, "Chọn Chế Độ Bật Gom Cuốn Chiếu");
    document.getElementById("btnBatchStop").onclick = async () => { try { await api.stopBatch(); toast("Đã tắt chế độ cuốn chiếu"); } catch (e) { toast(e.message, true); } };
    document.getElementById("btnStopAll").onclick = async () => { try { await api.stopAll(); toast("Đã dừng toàn bộ tab"); } catch (e) { toast(e.message, true); } };
    document.getElementById("btnArrange").onclick = async () => { try { const r = await api.arrangeWindows(); toast(`Đã xếp ${r.arranged} cửa sổ`); } catch (e) { toast(e.message, true); } };
    document.getElementById("btnQuit").onclick = async () => { if (confirm("Đóng toàn bộ tab và thoát tool?")) await api.quitApp(); };

    document.getElementById("btnModeVisible").onclick = () => executeLaunch(false);
    document.getElementById("btnModeHidden").onclick = () => executeLaunch(true);

    document.getElementById("btnQuickSaveIds").onclick = async () => {
      try {
        const r = await api.saveSettings(collectSettings(true));
        hydrateSettings(r.settings);
        const cnt = (r.settings.target_item_ids || []).length;
        toast(cnt > 0 ? `Đã lưu ${cnt} ID vật phẩm` : "Cảnh báo: danh sách ID đang trống — hãy nhập ít nhất 1 ID", cnt === 0);
      } catch (e) { toast(e.message, true); }
    };
    document.getElementById("btnSaveSettings").onclick = async () => {
      try {
        const r = await api.saveSettings(collectSettings(false));
        hydrateSettings(r.settings);
        const cnt = (r.settings.target_item_ids || []).length;
        toast(cnt > 0 ? "Đã lưu & đồng bộ cài đặt" : "Đã lưu nhưng danh sách ID đang trống!", cnt === 0);
      } catch (e) { toast(e.message, true); }
    };

    document.getElementById("btnSaveLockChar").onclick = async () => {
      try {
        await api.lockReceiverChar(activeLockAccId, Number(document.getElementById("lockCharInput").value) || 0);
        document.getElementById("modalLockChar").classList.add("hidden");
        toast("Đã cập nhật khóa CharID Acc Nhận");
      } catch (e) { toast(e.message, true); }
    };

    document.getElementById("btnResetFlags").onclick = async () => { try { await api.resetFlags([], true); toast("Đã reset trạng thái toàn bộ tài khoản"); } catch (e) { toast(e.message, true); } };
    document.getElementById("btnResetSel").onclick = async () => {
      if (!selected.size) return toast("Chọn ít nhất 1 acc", true);
      try { await api.resetFlags([...selected], false); toast("Đã reset cờ các acc đã chọn"); } catch (e) { toast(e.message, true); }
    };
    document.getElementById("btnStartSel").onclick = () => {
      if (!selected.size) return toast("Chọn ít nhất 1 acc", true);
      openLaunchModal({ type: "ids", ids: [...selected] }, `Chạy ${selected.size} Tài Khoản Đã Chọn`);
    };
    document.getElementById("btnStopSel").onclick = async () => {
      if (!selected.size) return toast("Chọn ít nhất 1 acc", true);
      try { await api.stopAccounts([...selected]); toast("Đã dừng các acc chọn"); } catch (e) { toast(e.message, true); }
    };
    document.getElementById("btnDelSel").onclick = async () => {
      if (!selected.size || !confirm(`Xóa ${selected.size} tài khoản đã chọn?`)) return;
      try { await api.deleteAccounts([...selected]); selected.clear(); updateBulkCount(); toast("Đã xóa"); } catch (e) { toast(e.message, true); }
    };
    document.getElementById("chkAll").onchange = (e) => {
      const visible = state ? rnd.filterRows(state.rows || [], filters) : [];
      visible.forEach((r) => {
        if (e.target.checked) selected.add(r.account.id);
        else selected.delete(r.account.id);
      });
      updateBulkCount();
      if (state) applyState(state);
    };

    ["searchAcc", "filterRole", "filterServer", "filterState"].forEach((id) => {
      const el = document.getElementById(id);
      const ev = id === "searchAcc" ? "oninput" : "onchange";
      el[ev] = () => {
        filters.search = document.getElementById("searchAcc").value;
        filters.role = document.getElementById("filterRole").value;
        filters.server = document.getElementById("filterServer").value;
        filters.state = document.getElementById("filterState").value;
        if (state) applyState(state);
      };
    });

    document.getElementById("btnClearHistory").onclick = async () => {
      if (!confirm("Xóa toàn bộ lịch sử?")) return;
      try { await api.clearHistory(); toast("Đã xóa lịch sử"); } catch (e) { toast(e.message, true); }
    };
    document.getElementById("btnClearLogs").onclick = async () => {
      try { await api.clearLogs(); toast("Đã dọn log"); } catch (e) { toast(e.message, true); }
    };
    document.getElementById("logLevelFilter").onchange = () => { if (state) rnd.renderLogs(state.logs, document.getElementById("logLevelFilter").value); };

    document.getElementById("btnImportProxies").onclick = async () => {
      try { const r = await api.importProxies(document.getElementById("pxInput").value, document.getElementById("pxDefaultType").value); document.getElementById("pxInput").value = ""; toast(`Đã thêm ${r.added} proxy`); } catch (e) { toast(e.message, true); }
    };
    document.getElementById("btnCheckProxies").onclick = async () => { toast("Đang kiểm tra proxy..."); try { await api.checkProxies(); toast("Đã kiểm tra xong toàn bộ proxy"); } catch (e) { toast(e.message, true); } };
    document.getElementById("btnDelDeadProxies").onclick = async () => {
      const dead = ((state && state.proxies) || []).filter((p) => p.status === "die").map((p) => p.id);
      if (!dead.length) return toast("Không có proxy die");
      try { await api.deleteProxies(dead); toast(`Đã xóa ${dead.length} proxy die`); } catch (e) { toast(e.message, true); }
    };

    document.getElementById("btnAddServer").onclick = async () => {
      try {
        await api.upsertServer({
          id: document.getElementById("svId").value.trim(),
          name: document.getElementById("svName").value.trim(),
          host: document.getElementById("svHost").value.trim(),
          port: Number(document.getElementById("svPort").value) || 14445,
        });
        toast("Đã lưu server tùy chỉnh");
      } catch (e) { toast(e.message, true); }
    };
    document.getElementById("btnCheckCaptcha").onclick = async () => {
      try {
        const r = await api.checkCaptcha(document.getElementById("cfgCaptchaUrl").value, document.getElementById("cfgCaptchaKey").value);
        const detail = r.detail ? ` · ${r.detail}` : "";
        toast(r.alive ? `${r.message || "Key sống"}${detail}` : (`Lỗi key: ${r.message || r.status || "không hợp lệ"}${detail}`), !r.alive);
      } catch (e) { toast(e.message, true); }
    };
    document.getElementById("btnTestTele").onclick = async () => {
      try { await api.testTelegram(document.getElementById("cfgTeleToken").value, document.getElementById("cfgTeleChat").value); toast("Đã gửi tin thử Telegram!"); } catch (e) { toast(e.message, true); }
    };
  }

  async function init() {
    bindEvents();
    try {
      const boot = await api.bootstrap();
      applyState(boot);
    } catch (e) {
      toast("Lỗi kết nối QLTK: " + e.message, true);
    }
    api.subscribeSSE(applyState);
  }

  init();
})();
