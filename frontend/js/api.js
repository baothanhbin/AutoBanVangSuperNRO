window.GomApi = (() => {
  async function req(url, body) {
    const opts = body !== undefined
      ? { method: "POST", headers: { "Content-Type": "application/json" }, body: JSON.stringify(body) }
      : { method: "GET" };
    const res = await fetch(url, opts);
    const data = await res.json().catch(() => ({}));
    if (!res.ok || data.ok === false) {
      throw new Error(data.error || ("HTTP " + res.status));
    }
    return data;
  }

  return {
    bootstrap: () => req("/api/bootstrap"),
    upsertAccount: (account) => req("/api/accounts/upsert", account),
    importAccounts: (p) => req("/api/accounts/import", p),
    importSharedAccounts: (raw, password, server) => req("/api/accounts/import_shared", {raw, password, server}),
    deleteAccounts: (ids) => req("/api/accounts/delete", { ids }),
    lockReceiverChar: (id, locked_char_id) => req("/api/accounts/lock_char", { id, locked_char_id }),
    resetFlags: (ids, all) => req("/api/accounts/reset_flags", { ids, all }),
    startAccounts: (ids, headless) => req("/api/accounts/start", { ids, headless }),
    scanAccounts: () => req("/api/accounts/scan", {}),
    stopAccounts: (ids) => req("/api/accounts/stop", { ids }),
    setAutoPaused: (id, paused) => req("/api/accounts/auto", { id, paused }),
    resetRadaCount: () => req("/api/rada/reset", {}),
    startBatch: (headless) => req("/api/batch/start", { headless }),
    stopBatch: () => req("/api/batch/stop", {}),
    stopAll: () => req("/api/stop_all", {}),
    arrangeWindows: () => req("/api/windows/arrange", {}),
    saveSettings: (cfg) => req("/api/settings/save", cfg),
    cancelTrade: (p) => req("/api/trade/cancel", p),
    clearHistory: () => req("/api/history/clear", {}),
    deleteHistory: (id) => req("/api/history/delete", { id }),
    clearLogs: () => req("/api/logs/clear", {}),
    importProxies: (raw, type) => req("/api/proxies/import", { raw, type }),
    checkProxies: () => req("/api/proxies/check", {}),
    deleteProxies: (ids) => req("/api/proxies/delete", { ids }),
    upsertServer: (sv) => req("/api/servers/upsert", sv),
    deleteServer: (id) => req("/api/servers/delete", { id }),
    checkCaptcha: (url, api_key) => req("/api/captcha/check", { url, api_key }),
    testTelegram: (token, chat_id) => req("/api/telegram/test", { token, chat_id }),
    quitApp: () => req("/api/app/quit", {}),
    subscribeSSE: (onState) => {
      const es = new EventSource("/api/events");
      es.addEventListener("state", (ev) => {
        try { onState(JSON.parse(ev.data)); } catch (_) {}
      });
      return es;
    }
  };
})();
