using System;
using System.Collections.Concurrent;
using System.Collections.Generic;
using System.Diagnostics;
using System.IO;
using System.Net.Sockets;
using System.Text;
using System.Text.Json;
using System.Threading;
using Mod.Core;
using ModKit;

namespace Mod.Gom
{
    /// <summary>
    /// Cầu nối TCP NDJSON 1-1 với Go Hub Auto Gom Vật Phẩm (127.0.0.1:20328) dùng Utf8JsonWriter (0 cảnh báo trim).
    /// </summary>
    public sealed class GomBridge
    {
        private const string BrandTitle = "MOD X";
        private const string BrandTeam = "H TEAM";
        private const string BrandKey = "HX9#2026!HTEAM@MODX";

        private readonly object _writeLock = new object();
        private readonly ConcurrentQueue<string> _incoming = new ConcurrentQueue<string>();

        private volatile bool _running;
        private volatile bool _connected;
        private TcpClient _client;
        private StreamWriter _writer;
        private Thread _worker;
        private long _lastTelemMs;

        public bool IsConnected => _connected;

        public static string ComputeSessionSig(string accountId)
        {
            string s = BrandTitle + ":" + BrandTeam + ":" + BrandKey + ":G:" + (accountId ?? "").Trim();
            ulong h = 14695981039346656037UL;
            for (int i = 0; i < s.Length; i++)
            {
                h ^= (byte)s[i];
                h *= 1099511628211UL;
            }
            return h.ToString("x16");
        }

        public void Start(string role)
        {
            if (_running || ModConfig.IpcPort <= 0) return;
            _running = true;
            _worker = new Thread(() => NetLoop(role)) { IsBackground = true, Name = "GomBridge" };
            _worker.Start();
        }

        public void Stop()
        {
            _running = false;
            CloseConn();
        }

        private void CloseConn()
        {
            _connected = false;
            lock (_writeLock)
            {
                try { _writer?.Dispose(); } catch { }
                _writer = null;
                try { _client?.Close(); } catch { }
                _client = null;
            }
        }

        private void NetLoop(string role)
        {
            while (_running)
            {
                try
                {
                    var cli = new TcpClient { NoDelay = true };
                    cli.Connect("127.0.0.1", ModConfig.IpcPort);
                    var ns = cli.GetStream();
                    var w = new StreamWriter(ns, new UTF8Encoding(false)) { AutoFlush = true };
                    var r = new StreamReader(ns, Encoding.UTF8);

                    lock (_writeLock) { _client = cli; _writer = w; _connected = true; }
                    SendHello(role);

                    while (_running && cli.Connected)
                    {
                        string line = r.ReadLine();
                        if (line == null) break;
                        if (line.Length > 0) _incoming.Enqueue(line);
                    }
                }
                catch { }
                finally { CloseConn(); }

                for (int i = 0; i < 20 && _running; i++) Thread.Sleep(100);
            }
        }

        private void SendLine(string json)
        {
            if (!_connected || string.IsNullOrEmpty(json)) return;
            lock (_writeLock)
            {
                if (!_connected || _writer == null) return;
                try { _writer.WriteLine(json); }
                catch { _connected = false; }
            }
        }

        private void SendHello(string role)
        {
            string accId = ModConfig.AccountId ?? "";
            using var ms = new MemoryStream();
            using (var w = new Utf8JsonWriter(ms))
            {
                w.WriteStartObject();
                w.WriteString("type", "hello");
                w.WriteString("account_id", accId);
                w.WriteString("username", ModConfig.Username ?? "");
                w.WriteString("role", role ?? "sender");
                w.WriteNumber("pid", Process.GetCurrentProcess().Id);
                w.WriteString("sig", ComputeSessionSig(accId));
                w.WriteEndObject();
            }
            SendLine(Encoding.UTF8.GetString(ms.ToArray()));
        }

        public void SendEvent(string kind, string message)
        {
            using var ms = new MemoryStream();
            using (var w = new Utf8JsonWriter(ms))
            {
                w.WriteStartObject();
                w.WriteString("type", "event");
                w.WriteString("account_id", ModConfig.AccountId ?? "");
                w.WriteString("username", ModConfig.Username ?? "");
                w.WriteStartObject("payload");
                w.WriteString("kind", kind ?? "log");
                w.WriteString("message", message ?? "");
                w.WriteEndObject();
                w.WriteEndObject();
            }
            SendLine(Encoding.UTF8.GetString(ms.ToArray()));
        }

        public void SendCaptcha(string reqId, byte[] pngBytes, string hint)
        {
            if (pngBytes == null || pngBytes.Length == 0) return;
            using var ms = new MemoryStream();
            using (var w = new Utf8JsonWriter(ms))
            {
                w.WriteStartObject();
                w.WriteString("type", "captcha_request");
                w.WriteString("account_id", ModConfig.AccountId ?? "");
                w.WriteString("username", ModConfig.Username ?? "");
                w.WriteStartObject("payload");
                w.WriteString("request_id", reqId ?? "");
                w.WriteString("image_b64", Convert.ToBase64String(pngBytes));
                w.WriteString("hint", hint ?? "");
                w.WriteEndObject();
                w.WriteEndObject();
            }
            SendLine(Encoding.UTF8.GetString(ms.ToArray()));
        }

        public void SendMeetZoneLocked(string sid, int mapId, int zoneId, int players, int maxPlayers)
        {
            using var ms = new MemoryStream();
            using (var w = new Utf8JsonWriter(ms))
            {
                w.WriteStartObject();
                w.WriteString("type", "meet_zone_locked");
                w.WriteString("account_id", ModConfig.AccountId ?? "");
                w.WriteString("username", ModConfig.Username ?? "");
                w.WriteStartObject("payload");
                w.WriteString("session_id", sid ?? "");
                w.WriteNumber("meet_map_id", mapId);
                w.WriteNumber("meet_zone_id", zoneId);
                w.WriteNumber("zone_players", players);
                w.WriteNumber("zone_max", maxPlayers);
                w.WriteEndObject();
                w.WriteEndObject();
            }
            SendLine(Encoding.UTF8.GetString(ms.ToArray()));
        }

        public void SendMeetZoneFailed(string sid, int mapId, int zoneId, string reason)
        {
            using var ms = new MemoryStream();
            using (var w = new Utf8JsonWriter(ms))
            {
                w.WriteStartObject();
                w.WriteString("type", "meet_zone_failed");
                w.WriteString("account_id", ModConfig.AccountId ?? "");
                w.WriteString("username", ModConfig.Username ?? "");
                w.WriteStartObject("payload");
                w.WriteString("session_id", sid ?? "");
                w.WriteNumber("meet_map_id", mapId);
                w.WriteNumber("meet_zone_id", zoneId);
                w.WriteString("reason", reason ?? "");
                w.WriteEndObject();
                w.WriteEndObject();
            }
            SendLine(Encoding.UTF8.GetString(ms.ToArray()));
        }

        public void SendTradeProgress(
            string sid, string stage, int actualQty, List<MatchedItemStat> items,
            int giverAfterBag, int giverAfterBox, int giverBagFree,
            int recvAfterBag, int recvAfterBox, int recvBagFree, int recvBoxFree, string reason,
            int giverAfterBagSlots = 0, int giverAfterBoxSlots = 0, int recvBagMatchedSlots = 0, int partnerCharId = 0)
        {
            using var ms = new MemoryStream();
            using (var w = new Utf8JsonWriter(ms))
            {
                w.WriteStartObject();
                w.WriteString("type", "trade_progress");
                w.WriteString("account_id", ModConfig.AccountId ?? "");
                w.WriteString("username", ModConfig.Username ?? "");
                w.WriteStartObject("payload");
                w.WriteString("session_id", sid ?? "");
                w.WriteString("stage", stage ?? "");
                if (partnerCharId > 0) w.WriteNumber("partner_char_id", partnerCharId);
                w.WriteNumber("actual_qty", actualQty);
                if (items != null && items.Count > 0)
                {
                    w.WriteStartArray("transferred_items");
                    for (int i = 0; i < items.Count; i++)
                    {
                        w.WriteStartObject();
                        w.WriteNumber("item_id", items[i].ItemId);
                        if (!string.IsNullOrEmpty(items[i].Name)) w.WriteString("name", items[i].Name);
                        w.WriteNumber("qty", items[i].Qty);
                        w.WriteEndObject();
                    }
                    w.WriteEndArray();
                }
                w.WriteNumber("giver_after_bag_qty", giverAfterBag);
                w.WriteNumber("giver_after_bag_slots", giverAfterBagSlots);
                w.WriteNumber("giver_after_box_qty", giverAfterBox);
                w.WriteNumber("giver_after_box_slots", giverAfterBoxSlots);
                w.WriteNumber("giver_bag_free", giverBagFree);
                w.WriteNumber("receiver_after_bag", recvAfterBag);
                w.WriteNumber("receiver_after_box", recvAfterBox);
                w.WriteNumber("receiver_bag_matched_slots", recvBagMatchedSlots);
                w.WriteNumber("receiver_bag_free", recvBagFree);
                w.WriteNumber("receiver_box_free", recvBoxFree);
                w.WriteString("reason", reason ?? "");
                w.WriteEndObject();
                w.WriteEndObject();
            }
            SendLine(Encoding.UTF8.GetString(ms.ToArray()));
        }

        public void SendInventorySynced(bool readyToSleep, bool bagBlockedFull, string reason, GomRuntimeConfig cfg)
        {
            Char me = GameOps.Me;
            if (me == null) return;
            GomInventory.CountMatched(me.arrItemBag, cfg.TargetItemIds, out int bagQty, out int bagSlots);
            GomInventory.CountMatched(me.arrItemBox, cfg.TargetItemIds, out int boxQty, out int boxSlots);
            int bagFree = GomInventory.CountFreeSlots(me.arrItemBag);
            int boxFree = GomInventory.CountFreeSlots(me.arrItemBox);
            bool storageFull = cfg.IsReceiver && bagFree == 0 && (!cfg.AutoStoreBox || boxFree == 0 || bagSlots == 0);
            var summary = GomInventory.SummarizeMatched(me.arrItemBag, me.arrItemBox, cfg.TargetItemIds, cfg.ScanBox);

            using var ms = new MemoryStream();
            using (var w = new Utf8JsonWriter(ms))
            {
                w.WriteStartObject();
                w.WriteString("type", "inventory_synced");
                w.WriteString("account_id", ModConfig.AccountId ?? "");
                w.WriteString("username", ModConfig.Username ?? "");
                w.WriteStartObject("payload");
                w.WriteNumber("char_id", me.charID);
                w.WriteString("char_name", me.cName ?? "");
                w.WriteNumber("bag_matched_qty", bagQty);
                w.WriteNumber("bag_matched_slots", bagSlots);
                w.WriteNumber("box_matched_qty", boxQty);
                w.WriteNumber("box_matched_slots", boxSlots);
                w.WriteNumber("bag_free", bagFree);
                w.WriteNumber("box_free", boxFree);
                w.WriteBoolean("box_ready", me.arrItemBox != null);
                WriteItemStats(w, "matched_items", summary);
                w.WriteBoolean("storage_full", storageFull);
                w.WriteBoolean("bag_blocked_full", bagBlockedFull);
                w.WriteBoolean("ready_to_sleep", readyToSleep);
                w.WriteString("reason", reason ?? "");
                w.WriteEndObject();
                w.WriteEndObject();
            }
            SendLine(Encoding.UTF8.GetString(ms.ToArray()));
        }

        public void MaybeSendTelemetry(GomEngine eng, long nowMs)
        {
            if (!_connected || nowMs - _lastTelemMs < 900L) return;
            _lastTelemMs = nowMs;
            Char me = GameOps.Me;
            int bagMax = me?.arrItemBag?.Length ?? 0;
            int boxMax = me?.arrItemBox?.Length ?? 0;
            int bagFree = GomInventory.CountFreeSlots(me?.arrItemBag);
            int boxFree = GomInventory.CountFreeSlots(me?.arrItemBox);
            GomInventory.CountMatched(me?.arrItemBag, eng.Config.TargetItemIds, out int bq, out int bs);
            GomInventory.CountMatched(me?.arrItemBox, eng.Config.TargetItemIds, out int xq, out int xs);
            var summary = GomInventory.SummarizeMatched(me?.arrItemBag, me?.arrItemBox, eng.Config.TargetItemIds, eng.Config.ScanBox);

            using var ms = new MemoryStream();
            using (var w = new Utf8JsonWriter(ms))
            {
                w.WriteStartObject();
                w.WriteString("type", "telemetry");
                w.WriteString("account_id", ModConfig.AccountId ?? "");
                w.WriteString("username", ModConfig.Username ?? "");
                w.WriteStartObject("payload");
                w.WriteNumber("char_id", me?.charID ?? 0);
                w.WriteString("char_name", me?.cName ?? "");
                w.WriteNumber("gender", me?.cgender ?? 0);
                w.WriteString("role", eng.Config.Role ?? "sender");
                w.WriteNumber("map_id", TileMap.mapID);
                w.WriteString("map_name", TileMap.mapName ?? "");
                w.WriteNumber("zone_id", TileMap.zoneID);
                w.WriteNumber("zone_players", GameScr.vCharInMap != null ? GameScr.vCharInMap.size() + 1 : 1);
                w.WriteNumber("zone_max", 15);
                w.WriteNumber("cx", me?.cx ?? 0);
                w.WriteNumber("cy", me?.cy ?? 0);
                w.WriteNumber("hp", me?.cHP ?? 0);
                w.WriteNumber("hp_max", me?.cHPFull ?? 0);
                w.WriteNumber("mp", me?.cMP ?? 0);
                w.WriteNumber("mp_max", me?.cMPFull ?? 0);
                w.WriteNumber("gold", me?.xu ?? 0);
                w.WriteNumber("bag_used", System.Math.Max(0, bagMax - bagFree));
                w.WriteNumber("bag_max", bagMax);
                w.WriteNumber("bag_free", bagFree);
                w.WriteNumber("box_used", System.Math.Max(0, boxMax - boxFree));
                w.WriteNumber("box_max", boxMax);
                w.WriteNumber("box_free", boxFree);
                w.WriteNumber("bag_matched_qty", bq);
                w.WriteNumber("bag_matched_slots", bs);
                w.WriteNumber("box_matched_qty", xq);
                w.WriteNumber("box_matched_slots", xs);
                WriteItemStats(w, "matched_items", summary);
                w.WriteString("fsm_state", eng.FsmState ?? "");
                w.WriteString("status_text", eng.StatusText ?? "");
                w.WriteBoolean("paused", eng.Config.Paused);
                w.WriteBoolean("black_screen", false);
                w.WriteString("active_proxy", ModConfig.ProxySpec ?? "");
                w.WriteEndObject();
                w.WriteEndObject();
            }
            SendLine(Encoding.UTF8.GetString(ms.ToArray()));
        }

        private static void WriteItemStats(Utf8JsonWriter w, string propName, List<MatchedItemStat> list)
        {
            if (list == null || list.Count == 0) return;
            w.WriteStartArray(propName);
            for (int i = 0; i < list.Count; i++)
            {
                w.WriteStartObject();
                w.WriteNumber("item_id", list[i].ItemId);
                if (!string.IsNullOrEmpty(list[i].Name)) w.WriteString("name", list[i].Name);
                w.WriteNumber("qty", list[i].Qty);
                if (list[i].Slots > 0) w.WriteNumber("slots", list[i].Slots);
                w.WriteEndObject();
            }
            w.WriteEndArray();
        }

        public void PumpCommands(GomEngine eng)
        {
            while (_incoming.TryDequeue(out string line))
            {
                try
                {
                    using var doc = JsonDocument.Parse(line);
                    var root = doc.RootElement;
                    string cmd = GomRuntimeConfig.Str(root, "cmd", "");
                    root.TryGetProperty("data", out var data);
                    switch (cmd)
                    {
                        case "config_sync":
                            eng.ApplyConfigJson(data);
                            break;
                        case "trade_assign":
                            eng.AssignTrade(GomTradeAssignment.FromJson(data));
                            break;
                        case "trade_zone_update":
                            eng.Trade.OnZoneUpdate(data);
                            break;
                        case "trade_cancel":
                            eng.Trade.OnCancelCommand(GomRuntimeConfig.Str(data, "session_id", ""), GomRuntimeConfig.Str(data, "reason", ""));
                            break;
                        case "post_trade_action":
                            eng.HandlePostTradeAction(GomRuntimeConfig.Str(data, "action", "standby"));
                            break;
                        case "sync_inventory":
                            eng.RequestInventorySync();
                            break;
                        case "pause":
                            eng.Config.Paused = true;
                            break;
                        case "resume":
                            eng.Config.Paused = false;
                            break;
						case "auto_control":
							eng.SetTradeLimit(GomRuntimeConfig.Int(data, "max_per_trade", int.MaxValue));
							eng.SetAutoEnabled(GomRuntimeConfig.Bool(data, "enabled", true));
							break;
                        case "captcha_answer":
                            string ans = GomRuntimeConfig.Str(data, "answer", "");
                            if (!string.IsNullOrEmpty(ans)) CaptchaSender.Instance.EnqueueAnswer(ans);
                            break;
                        case "exit":
                            try { GameApplication.exit(); } catch { }
                            break;
                    }
                }
                catch { }
            }
        }
    }
}
