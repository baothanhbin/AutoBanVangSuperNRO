(() => {
  const api = window.GomApi;
  const field = id => document.getElementById(id);
  const fields = ['itemId', 'qty', 'mapId', 'zoneId', 'partner', 'radaGoal'];
  const escapeHtml = value => String(value ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
  const radaCount = items => (items || []).find(item => Number(item.item_id) === 281)?.qty ?? 0;
  let state = null, settingsDirty = false, serverLoaded = false;

  function notice(text, error = false) {
    const box = field('message');
    box.textContent = text;
    box.classList.toggle('error', error);
  }
  function fillSettings(settings) {
    field('itemId').value = settings.target_item_ids?.[0] ?? 281;
    field('qty').value = settings.rada_per_trade ?? 1;
    field('mapId').value = settings.meet_map_id ?? 0;
    field('zoneId').value = settings.meet_zone_id ?? 9;
    field('partner').value = settings.partner_name || '';
    field('radaGoal').value = settings.rada_trade_goal ?? 0;
    field('savedHint').textContent = '';
  }
  function draw(data) {
    state = data;
    field('sheetStatus').textContent = data.sheet_status || '';
    const traded = Number(data.rada_traded) || 0;
    const goal = Number(data.settings?.rada_trade_goal) || 0;
    field('tradedRada').textContent = traded.toLocaleString('vi-VN');
    field('tradeGoalStatus').textContent = goal > 0 ? `${traded.toLocaleString('vi-VN')} / ${goal.toLocaleString('vi-VN')}${traded >= goal ? ' · Đã đạt mục tiêu' : ''}` : 'Chưa đặt mục tiêu';
    if (!settingsDirty) fillSettings(data.settings || {});
    if (!serverLoaded) {
      const servers = data.servers || [];
      const options = servers.map(s => `<option value="${escapeHtml(s.id)}">${escapeHtml(s.name)} (${escapeHtml(s.id)})</option>`).join('');
      field('server').innerHTML = options;
      field('bulkServer').innerHTML = options;
      serverLoaded = true;
    }
    const allRows = (data.rows || []).filter(r => r.account?.role === 'sender');
    const search = field('accountSearch').value.trim().toLocaleLowerCase('vi-VN');
    const filter = field('accountFilter').value;
    const rows = allRows.filter(r => {
      const running = !!r.runtime?.running;
      return (!search || String(r.account.username || '').toLocaleLowerCase('vi-VN').includes(search))
        && (filter === 'all' || (filter === 'running' ? running : !running));
    });
    field('totalAccounts').textContent = allRows.length;
    field('runningAccounts').textContent = allRows.filter(r => r.runtime?.running).length;
    field('syncedRada').textContent = allRows.reduce((total, r) => {
      const syncedAt = Number(r.account.last_inventory_sync) || 0;
      const live = r.runtime?.running && r.runtime?.connected && (data.settings?.target_item_ids || []).includes(281);
      const known = live || (syncedAt > 0 && (r.account.last_inventory_target_ids || []).includes(281));
      return total + (known ? Number(radaCount(live ? r.runtime.matched_items : r.account.matched_items)) || 0 : 0);
    }, 0).toLocaleString('vi-VN');
    field('accountCount').textContent = rows.length === allRows.length ? `${allRows.length} tài khoản` : `${rows.length} / ${allRows.length} tài khoản`;
    const scan = data.scan || {};
    field('scanAccounts').disabled = !!scan.running;
    field('scanAccounts').textContent = scan.running ? `Đang quét ${scan.done || 0}/${scan.total || 0}` : 'Quét rada tất cả acc';
    field('accounts').innerHTML = rows.length ? rows.map(r => {
      const a = r.account, rt = r.runtime || {}, running = !!rt.running;
      const syncedAt = Number(a.last_inventory_sync) || 0;
      const live = running && rt.connected && (data.settings?.target_item_ids || []).includes(281);
      const known = live || (syncedAt > 0 && (a.last_inventory_target_ids || []).includes(281));
      const count = live ? radaCount(rt.matched_items) : radaCount(a.matched_items);
      const stamp = syncedAt ? new Date(syncedAt).toLocaleString('vi-VN') : '';
      const paused = !!rt.auto_paused;
      const pauseLabel = rt.goal_auto_paused ? 'Đạt mục tiêu' : 'Đã dừng auto';
      const autoButton = running ? (paused
        ? `<button type="button" class="button button-small button-secondary" data-auto-resume="${escapeHtml(a.id)}" ${rt.goal_auto_paused ? 'disabled' : ''}>${rt.goal_auto_paused ? 'Đạt mục tiêu' : 'Tiếp tục auto'}</button>`
        : `<button type="button" class="button button-small button-secondary" data-auto-pause="${escapeHtml(a.id)}">Dừng auto</button>`) : '';
      return `<div class="account-row">
        <div><span class="account-name">${escapeHtml(a.username)}</span><span class="account-meta">${escapeHtml(a.server)} · CharID ${rt.char_id || '—'}</span></div>
        <div class="account-inventory">Rada ID 281<strong>${known ? escapeHtml(count) : '—'}</strong><small>${known ? (live ? 'Trực tiếp' : `Cập nhật ${escapeHtml(stamp)}`) : 'Chưa đồng bộ'}</small></div>
        <div class="account-state"><span class="pill${paused ? ' paused' : running ? ' running' : ''}">${paused ? pauseLabel : running ? 'Đang chạy' : 'Đã dừng'}</span><span class="account-status">${escapeHtml(rt.status_text || 'Chưa có trạng thái')}</span></div>
        <div class="account-actions"><button type="button" class="button button-small button-secondary" data-start="${escapeHtml(a.id)}" ${running ? 'disabled' : ''}>Chạy</button>${autoButton}<button type="button" class="button button-small button-secondary" data-stop="${escapeHtml(a.id)}" ${running ? '' : 'disabled'}>Đóng tab</button><button type="button" class="button button-small button-danger" data-delete="${escapeHtml(a.id)}">Xóa</button></div>
      </div>`;
    }).join('') : `<div class="empty">${allRows.length ? 'Không có tài khoản khớp bộ lọc.' : 'Chưa có tài khoản gửi. Thêm tài khoản ở form phía trên.'}</div>`;
    const history = (data.history || []).filter(h => h.status === 'success');
    field('historyCount').textContent = history.length;
    field('historyRows').innerHTML = history.length ? history.map(h => {
      const when = new Date(h.timestamp).toLocaleString('vi-VN');
      const items = (h.items || []).map(item => `ID ${escapeHtml(item.item_id)} × ${escapeHtml(item.qty)}`).join(', ') || '—';
      return `<tr><td>${escapeHtml(when)}</td><td>${escapeHtml(h.giver_name || '—')}<span class="account-meta">${escapeHtml(h.server || '')}</span></td><td>${escapeHtml(h.receiver_name || '—')}<span class="account-meta">CharID ${escapeHtml(h.receiver_char_id || '—')}</span></td><td>${items}</td><td class="number">${escapeHtml(h.total_qty)}</td><td class="history-actions"><button type="button" class="button button-small button-danger" data-history-delete="${escapeHtml(h.id)}">Xóa</button></td></tr>`;
    }).join('') : '<tr><td colspan="6" class="history-empty">Chưa có giao dịch hoàn tất.</td></tr>';
  }
  field('accountSearch').addEventListener('input', () => { if (state) draw(state); });
  field('accountFilter').addEventListener('change', () => { if (state) draw(state); });
  document.querySelectorAll('[data-account-mode]').forEach(button => button.addEventListener('click', () => {
    const bulk = button.dataset.accountMode === 'bulk';
    field('accountForm').hidden = bulk;
    field('bulkAccountForm').hidden = !bulk;
    document.querySelectorAll('[data-account-mode]').forEach(tab => {
      const active = tab === button;
      tab.classList.toggle('active', active);
      tab.setAttribute('aria-selected', String(active));
    });
  }));
  function intValue(id, min, max) {
    const raw = field(id).value.trim();
    const n = Number(raw);
    return raw !== '' && Number.isInteger(n) && n >= min && n <= max ? n : null;
  }
  fields.forEach(id => field(id).addEventListener('input', () => { settingsDirty = true; field('savedHint').textContent = 'Có thay đổi chưa lưu'; }));
  field('settingsForm').addEventListener('submit', async event => {
    event.preventDefault();
    if (!state) return;
    const itemId = intValue('itemId', 0, 32767), qty = intValue('qty', 1, 2147483647), radaGoal = intValue('radaGoal', 0, 1000000000);
    const mapId = intValue('mapId', 0, 255), zoneId = intValue('zoneId', 0, 99), partner = field('partner').value.trim();
    if ([itemId, qty, mapId, zoneId, radaGoal].some(v => v === null) || !partner || partner.length > 80) { notice('Kiểm tra lại cấu hình và tên người nhận.', true); return; }
    try {
      const config = {...state.settings, target_item_ids:[itemId], rada_per_trade:qty, rada_trade_goal:radaGoal, meet_map_id:mapId, meet_zone_id:zoneId, partner_name:partner, partner_char_id:0, scan_box:true, headless:false};
      await api.saveSettings(config);
      settingsDirty = false;
      draw(await api.bootstrap());
      field('savedHint').textContent = 'Đã lưu';
      notice('Đã lưu cấu hình.');
    } catch (error) { notice(error.message, true); }
  });
  field('accountForm').addEventListener('submit', async event => {
    event.preventDefault();
    const username = field('username').value.trim(), password = field('password').value, server = field('server').value;
    if (!username || !password || !server) { notice('Điền tài khoản, mật khẩu và máy chủ.', true); return; }
    try {
      await api.upsertAccount({username, password, server, role:'sender', enabled:true, proxy_id:'home'});
      field('username').value = ''; field('password').value = '';
      draw(await api.bootstrap()); notice('Đã thêm tài khoản.');
    } catch (error) { notice(error.message, true); }
  });
  field('bulkAccountForm').addEventListener('submit', async event => {
    event.preventDefault();
    const raw = field('bulkUsers').value, password = field('bulkPassword').value, server = field('bulkServer').value;
    if (!raw.trim() || !password || !server) { notice('Điền danh sách, mật khẩu chung và máy chủ.', true); return; }
    try {
      const result = await api.importSharedAccounts(raw, password, server);
      field('bulkUsers').value = '';
      field('bulkPassword').value = '';
      draw(await api.bootstrap());
      notice(`Đã thêm hoặc cập nhật ${result.count} tài khoản.`);
    } catch (error) { notice(error.message, true); }
  });
  field('accounts').addEventListener('click', async event => {
    const button = event.target.closest('button');
    if (!button || button.disabled) return;
    const id = button.dataset.start || button.dataset.stop || button.dataset.delete || button.dataset.autoPause || button.dataset.autoResume;
    try {
      if (button.dataset.start) {
        if (settingsDirty) { notice('Lưu cấu hình trước khi chạy.', true); return; }
        if (!state?.settings?.partner_name) { notice('Nhập tên người nhận rồi lưu cấu hình.', true); return; }
        await api.startAccounts([id], false); notice('Đang mở tài khoản.');
      } else if (button.dataset.autoPause) { await api.setAutoPaused(id, true); notice('Đã dừng auto, game vẫn mở. Giao dịch đang mở sẽ hoàn tất.'); }
      else if (button.dataset.autoResume) { await api.setAutoPaused(id, false); notice('Đã tiếp tục auto giao dịch.'); }
      else if (button.dataset.stop) { await api.stopAccounts([id]); notice('Đã đóng tab game.'); }
      else if (button.dataset.delete) { if (!window.confirm('Xóa tài khoản này?')) return; await api.deleteAccounts([id]); notice('Đã xóa tài khoản.'); }
      draw(await api.bootstrap());
    } catch (error) { notice(error.message, true); }
  });
  field('scanAccounts').addEventListener('click', async () => {
    try { const result = await api.scanAccounts(); notice(`Đang quét ${result.total} acc, từng acc sẽ tự đóng game sau khi đồng bộ.`); draw(await api.bootstrap()); }
    catch (error) { notice(error.message, true); }
  });
  field('resetRadaCount').addEventListener('click', async () => {
    if (!window.confirm('Reset bộ đếm rada về 0? Lịch sử vẫn giữ nguyên và auto có thể tiếp tục mời giao dịch.')) return;
    try { await api.resetRadaCount(); draw(await api.bootstrap()); notice('Đã reset bộ đếm rada.'); }
    catch (error) { notice(error.message, true); }
  });
  field('historyRows').addEventListener('click', async event => {
    const id = event.target.closest('[data-history-delete]')?.dataset.historyDelete;
    if (!id || !window.confirm('Xóa dòng lịch sử giao dịch này?')) return;
    try { await api.deleteHistory(id); draw(await api.bootstrap()); notice('Đã xóa lịch sử.'); }
    catch (error) { notice(error.message, true); }
  });
  field('clearHistory').addEventListener('click', async () => {
    if (!window.confirm('Xóa toàn bộ lịch sử giao dịch?')) return;
    try { await api.clearHistory(); draw(await api.bootstrap()); notice('Đã xóa toàn bộ lịch sử.'); }
    catch (error) { notice(error.message, true); }
  });
  api.bootstrap().then(draw).catch(error => notice(error.message, true));
  api.subscribeSSE(draw);
})();
