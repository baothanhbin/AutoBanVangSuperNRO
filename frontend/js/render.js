window.GomRender = (() => {
  const esc = (s) => String(s == null ? "" : s)
    .replace(/&/g, "&amp;").replace(/</g, "&lt;").replace(/>/g, "&gt;").replace(/"/g, "&quot;");

  function fmtTime(ms) {
    if (!ms) return "";
    const d = new Date(ms);
    return d.toLocaleTimeString("vi-VN", { hour12: false }) + " " + d.toLocaleDateString("vi-VN");
  }

  function renderSummary(s, appVer) {
    document.getElementById("appVersionSub").textContent = "Auto Gom Vật Phẩm " + (appVer || "");
    document.getElementById("statReceivers").textContent = `${s.receivers_total} kho · ${s.receivers_locked} khóa ID`;
    document.getElementById("statSenders").textContent = `${s.senders_done} xong / ${s.senders_pending} chờ`;
    document.getElementById("statTrades").textContent = `${s.active_trade_sessions} đang GD · ${s.queued_trades} hàng đợi`;
    document.getElementById("statCollected").textContent = `${s.total_items_collected} món (${s.total_trades_ok} lượt)`;
    document.getElementById("statRam").textContent = `${s.running_count} tab · ${s.total_ram_mb} MB`;

    document.getElementById("btnBatchStart").classList.toggle("hidden", !!s.batch_running);
    document.getElementById("btnBatchStop").classList.toggle("hidden", !s.batch_running);
  }

  function renderPresets(presets, onAddIds) {
    const box = document.getElementById("presetRow");
    box.innerHTML = "";
    (presets || []).forEach((p) => {
      const btn = document.createElement("button");
      btn.type = "button";
      btn.className = "preset-chip";
      btn.textContent = "+ " + p.label;
      btn.onclick = () => onAddIds(p.ids || []);
      box.appendChild(btn);
    });
  }

  function renderTradeStrip(trade, onCancel) {
    const el = document.getElementById("tradeStrip");
    const sessions = (trade && trade.sessions) || [];
    const queue = (trade && trade.queue) || [];
    if (sessions.length === 0 && queue.length === 0) {
      el.classList.add("hidden");
      return;
    }
    el.classList.remove("hidden");
    let html = `<strong style="color:#fbbf24">🔄 Đang Gom (${sessions.length}) · Hàng Đợi (${queue.length}):</strong>`;
    sessions.forEach((s) => {
      html += `<span class="trade-pill">
        <span><b>${esc(s.giver_name)}</b> (#${s.giver_char_id}) → <b>${esc(s.receiver_name)}</b> (#${s.receiver_char_id})</span>
        <span class="badge badge-run">${esc(s.stage)} · M${s.meet_map_id}${s.meet_zone_id >= 0 ? " K" + s.meet_zone_id : ""}</span>
        <button class="btn btn-danger btn-xs" data-cancel-sid="${esc(s.session_id)}">Hủy</button>
      </span>`;
    });
    el.innerHTML = html;
    el.querySelectorAll("[data-cancel-sid]").forEach((b) => {
      b.onclick = () => onCancel(b.getAttribute("data-cancel-sid"));
    });
  }

  function filterRows(rows, filters) {
    const q = (filters.search || "").toLowerCase();
    return (rows || []).filter((r) => {
      const a = r.account, rt = r.runtime;
      if (filters.role !== "all" && a.role !== filters.role) return false;
      if (filters.server !== "all" && a.server !== filters.server) return false;
      if (filters.state === "running" && !rt.running) return false;
      if (filters.state === "done" && !a.transfer_done) return false;
      if (filters.state === "warn" && !a.char_id_mismatch && !a.bag_blocked_full && !a.storage_full && !rt.last_error) return false;
      if (q) {
        const hay = `${a.username} ${rt.char_name || a.char_name} ${rt.char_id || a.char_id} ${a.locked_char_id}`.toLowerCase();
        if (!hay.includes(q)) return false;
      }
      return true;
    });
  }

  function renderAccounts(rows, selectedSet, filters, handlers) {
    const tbody = document.getElementById("accountsBody");
    const filtered = filterRows(rows, filters);

    if (filtered.length === 0) {
      tbody.innerHTML = `<tr><td colspan="9" style="text-align:center;color:#8b9bb8;padding:24px">Chưa có tài khoản khớp bộ lọc — bấm <b>+ Thêm Acc Nhận</b> và <b>+ Thêm Acc Chuyển</b> để bắt đầu.</td></tr>`;
      return;
    }

    tbody.innerHTML = filtered.map((r) => {
      const a = r.account, rt = r.runtime;
      const checked = selectedSet.has(a.id) ? "checked" : "";
      const charId = rt.char_id || a.char_id || 0;
      const charName = rt.char_name || a.char_name || "Chưa vào game";
      const isRecv = a.role === "receiver";

      let roleHtml = isRecv
        ? `<span class="badge badge-recv">NHẬN · KHO</span>`
        : `<span class="badge badge-send">CHUYỂN</span>`;
      if (isRecv) {
        if (a.char_id_mismatch) {
          roleHtml += ` <span class="badge badge-err" data-lock-id="${esc(a.id)}" title="Bấm để sửa khóa CharID">⚠ LỆCH #${a.locked_char_id}</span>`;
        } else if (a.locked_char_id > 0) {
          roleHtml += ` <span class="badge badge-lock" data-lock-id="${esc(a.id)}" title="Đã khóa cứng CharID (bấm để đổi)">🔒 #${a.locked_char_id}</span>`;
        } else {
          roleHtml += ` <span class="badge badge-lock" data-lock-id="${esc(a.id)}" title="Bấm để ghim CharID thủ công">🔓 Tự khóa</span>`;
        }
      }

      const items = (rt.matched_items && rt.matched_items.length ? rt.matched_items : a.matched_items) || [];
      const itemSummary = items.slice(0, 4).map((x) => `${x.name ? x.name : "ID " + x.item_id}×${x.qty}`).join(", ");
      const bagQ = rt.running ? rt.bag_matched_qty : a.bag_matched_qty;
      const boxQ = rt.running ? rt.box_matched_qty : a.box_matched_qty;

      let stateBadge = `<span class="badge">NGHỈ</span>`;
      if (a.char_id_mismatch) stateBadge = `<span class="badge badge-err">LỆCH CHARID</span>`;
      else if (a.bag_blocked_full) stateBadge = `<span class="badge badge-warn">TÚI ĐẦY 0 Ô</span>`;
      else if (a.storage_full) stateBadge = `<span class="badge badge-warn">KHO ĐẦY</span>`;
      else if (a.transfer_done) stateBadge = `<span class="badge badge-ok">✓ ĐÃ XONG</span>`;
      else if (rt.running) stateBadge = `<span class="badge badge-run">${esc(rt.fsm_state || "RUNNING")}${rt.headless ? " · ẨN" : " · HIỆN"}</span>`;

      const mapText = rt.running && rt.connected && (rt.char_id > 0 || rt.map_name)
        ? `M${rt.map_id} ${esc(rt.map_name || "")} · K${rt.zone_id}`
        : "—";
      const freeText = `Túi ${rt.bag_free ?? a.bag_free} · Rương ${rt.box_free ?? a.box_free}`;

      return `<tr>
        <td><input type="checkbox" class="row-chk" data-id="${esc(a.id)}" ${checked} /></td>
        <td>
          <div><b>${esc(a.username)}</b></div>
          <div class="sub-text">${esc(charName)}${charId > 0 ? " · #" + charId : ""}</div>
        </td>
        <td>${roleHtml}</td>
        <td><b>${esc(a.server)}</b></td>
        <td>${mapText}</td>
        <td>
          <div><b>Túi: ${bagQ}</b> · <b style="color:#fbbf24">Rương: ${boxQ}</b></div>
          <div class="sub-text">${esc(itemSummary || "—")}</div>
        </td>
        <td>${freeText}</td>
        <td>
          <div>${stateBadge}</div>
          <div class="sub-text">${esc(rt.status_text || a.last_status_note || "")}</div>
        </td>
        <td>
          <div class="row-gap">
            ${rt.running
              ? `<button class="btn btn-warn btn-xs" data-stop-one="${esc(a.id)}">Dừng</button>`
              : `<button class="btn btn-primary btn-xs" data-start-one="${esc(a.id)}">Chạy</button>`}
            <button class="btn btn-danger btn-xs" data-del-one="${esc(a.id)}">✕</button>
          </div>
        </td>
      </tr>`;
    }).join("");

    tbody.querySelectorAll(".row-chk").forEach((c) => {
      c.onchange = () => handlers.onToggleSelect(c.getAttribute("data-id"), c.checked);
    });
    tbody.querySelectorAll("[data-start-one]").forEach((b) => {
      b.onclick = () => handlers.onStartOne(b.getAttribute("data-start-one"));
    });
    tbody.querySelectorAll("[data-stop-one]").forEach((b) => {
      b.onclick = () => handlers.onStopOne(b.getAttribute("data-stop-one"));
    });
    tbody.querySelectorAll("[data-del-one]").forEach((b) => {
      b.onclick = () => handlers.onDeleteOne(b.getAttribute("data-del-one"));
    });
    tbody.querySelectorAll("[data-lock-id]").forEach((b) => {
      b.onclick = () => handlers.onOpenLockChar(b.getAttribute("data-lock-id"));
    });
  }

  function renderHistory(history) {
    const tbody = document.getElementById("historyBody");
    if (!history || history.length === 0) {
      tbody.innerHTML = `<tr><td colspan="8" style="text-align:center;color:#8b9bb8;padding:24px">Chưa có lịch sử gom vật phẩm.</td></tr>`;
      return;
    }
    tbody.innerHTML = history.map((h) => {
      const itemsTxt = (h.items || []).map((i) => `${i.name ? i.name + " " : ""}[ID ${i.item_id}] ×${i.qty}`).join(", ") || "—";
      const cls = h.status === "success" ? "badge-ok" : "badge-warn";
      return `<tr>
        <td>${esc(fmtTime(h.timestamp))}</td>
        <td><b>${esc(h.server)}</b></td>
        <td>${esc(h.giver_name)} <span class="sub-text">#${h.giver_char_id}</span></td>
        <td>${esc(h.receiver_name)} <span class="sub-text">#${h.receiver_char_id}</span></td>
        <td>${esc(itemsTxt)}</td>
        <td><b class="accent-green">${h.total_qty}</b></td>
        <td>M${h.meet_map_id} · K${h.meet_zone_id}</td>
        <td><span class="badge ${cls}">${esc(h.status)}</span> <span class="sub-text">${esc(h.note || "")}</span></td>
      </tr>`;
    }).join("");
  }

  function renderProxies(proxies) {
    const tbody = document.getElementById("proxiesBody");
    if (!proxies || proxies.length === 0) {
      tbody.innerHTML = `<tr><td colspan="4" style="text-align:center;color:#8b9bb8">Chưa có Proxy (đang dùng mạng gốc).</td></tr>`;
      return;
    }
    tbody.innerHTML = proxies.map((p) => {
      const cls = p.status === "live" ? "badge-ok" : (p.status === "die" ? "badge-err" : "");
      return `<tr>
        <td>${esc((p.type || "http").toUpperCase())}</td>
        <td><code>${esc(p.raw)}</code></td>
        <td><span class="badge ${cls}">${esc(p.status || "unknown")}</span></td>
        <td>${p.ping_ms ? p.ping_ms + "ms" : "—"}</td>
      </tr>`;
    }).join("");
  }

  function renderLogs(logs, levelFilter) {
    const box = document.getElementById("logsBox");
    const list = (logs || []).filter((l) => levelFilter === "ALL" || l.level === levelFilter);
    box.innerHTML = list.map((l) =>
      `<div class="log-line log-${esc(l.level)}">[${esc(l.time_str)}] [${esc(l.level)}]${l.server ? " [" + esc(l.server) + "]" : ""}${l.username ? " " + esc(l.username) + ":" : ""} ${esc(l.message)}</div>`
    ).join("");
  }

  return { esc, filterRows, renderSummary, renderPresets, renderTradeStrip, renderAccounts, renderHistory, renderProxies, renderLogs };
})();
