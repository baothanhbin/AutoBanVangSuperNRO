using System;
using System.Collections.Generic;
using System.IO;
using System.Text.Json;

namespace Mod.Gom
{
    public sealed class GomRuntimeConfig
    {
        public const int MapDaoKame = 5;
        public const int MapSieuThi = 84;
        public const int MapRadaTrade = 0;
        public const int RadaItemId = 281;
        public const int MaxTradeSlots = 20;

        public string Role = "sender"; // "receiver" | "sender"
        public int LockedCharId;
        public List<int> TargetItemIds = new List<int> { RadaItemId };
        public bool ScanBox = true;
        public bool AutoStoreBox = true;
        public bool StrictCharIdLock = true;
        public bool AutoStopWhenDone = true;
        public bool KeepReceiverOpen = true;
        public int MeetMapId = MapRadaTrade;
        public int MeetZoneId = 9;
        public int PartnerCharId;
        public string PartnerName = "";
        public int RadaPerTrade = 1;
        public int TradeTimeoutSec = 100;
        public double GameSpeed = 1.5;
        public int CharSpeed = 9;
        public bool Paused;
		public bool AutoPauseRequested;

        public bool IsReceiver => string.Equals(Role, "receiver", StringComparison.OrdinalIgnoreCase);

        public static GomRuntimeConfig FromFile(string path)
        {
            var c = new GomRuntimeConfig();
            if (string.IsNullOrEmpty(path) || !File.Exists(path)) return c;
            try
            {
                using var doc = JsonDocument.Parse(File.ReadAllText(path));
                c.ApplyJson(doc.RootElement);
            }
            catch { }
            return c;
        }

        public void ApplyJson(JsonElement root)
        {
            if (root.ValueKind != JsonValueKind.Object) return;
            bool hasNested = root.TryGetProperty("settings", out var nested) && nested.ValueKind == JsonValueKind.Object;
            JsonElement s = hasNested ? nested : root;

            string r = Str(root, "role", Role).Trim().ToLowerInvariant();
            if (r == "receiver" || r == "sender") Role = r;
            LockedCharId = System.Math.Max(0, Int(root, "locked_char_id", LockedCharId));

            if (s.ValueKind == JsonValueKind.Object && s.TryGetProperty("target_item_ids", out var idsEl) && idsEl.ValueKind == JsonValueKind.Array)
            {
                TargetItemIds.Clear();
                foreach (var it in idsEl.EnumerateArray())
                    if (it.TryGetInt32(out int tid) && tid >= 0 && !TargetItemIds.Contains(tid))
                        TargetItemIds.Add(tid);
            }

            ScanBox = Bool(s, "scan_box", ScanBox);
            AutoStoreBox = Bool(s, "auto_store_box", AutoStoreBox);
            StrictCharIdLock = Bool(s, "strict_char_id_lock", StrictCharIdLock);
            AutoStopWhenDone = Bool(s, "auto_stop_when_done", AutoStopWhenDone);
            KeepReceiverOpen = Bool(s, "keep_receiver_open", KeepReceiverOpen);
            if (TargetItemIds.Count != 1) TargetItemIds = new List<int> { RadaItemId };
            MeetMapId = System.Math.Clamp(Int(s, "meet_map_id", MeetMapId), 0, 255);
            MeetZoneId = System.Math.Clamp(Int(s, "meet_zone_id", MeetZoneId), 0, 99);
            PartnerCharId = System.Math.Max(0, Int(s, "partner_char_id", PartnerCharId));
            PartnerName = Str(s, "partner_name", PartnerName).Trim();
            RadaPerTrade = System.Math.Max(1, Int(s, "rada_per_trade", RadaPerTrade));
			AutoPauseRequested = Bool(s, "auto_pause_requested", AutoPauseRequested);
            TradeTimeoutSec = System.Math.Clamp(Int(s, "trade_timeout_sec", TradeTimeoutSec), 30, 600);
            GameSpeed = System.Math.Clamp(Dbl(s, "game_speed", GameSpeed), 1.0, 4.0);
            CharSpeed = System.Math.Clamp(Int(s, "char_speed", CharSpeed), 4, 15);
        }

        public static string Str(JsonElement el, string key, string def)
        {
            if (el.ValueKind == JsonValueKind.Object && el.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.String)
                return p.GetString() ?? def;
            return def;
        }

        public static int Int(JsonElement el, string key, int def)
        {
            if (el.ValueKind == JsonValueKind.Object && el.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.Number && p.TryGetInt32(out int v))
                return v;
            return def;
        }

        public static double Dbl(JsonElement el, string key, double def)
        {
            if (el.ValueKind == JsonValueKind.Object && el.TryGetProperty(key, out var p) && p.ValueKind == JsonValueKind.Number && p.TryGetDouble(out double v))
                return v;
            return def;
        }

        public static bool Bool(JsonElement el, string key, bool def)
        {
            if (el.ValueKind == JsonValueKind.Object && el.TryGetProperty(key, out var p))
            {
                if (p.ValueKind == JsonValueKind.True) return true;
                if (p.ValueKind == JsonValueKind.False) return false;
            }
            return def;
        }
    }

    public sealed class GomTradeAssignment
    {
        public string SessionId = "";
        public string Role = "giver"; // "giver" | "receiver"
        public int PartnerCharId;
        public string PartnerCharName = "";
        public List<int> TargetItemIds = new List<int>();
        public int MaxSlots = GomRuntimeConfig.MaxTradeSlots;
        public int MeetMapId = GomRuntimeConfig.MapRadaTrade;
        public int MeetZoneId = -1;
        public bool IsZonePicker;
        public string PreAction = "none"; // "none" | "withdraw_items" | "store_items"
        public int TimeoutSec = 100;
        public bool StrictCharLock = true;
        public int RadaPerTrade = int.MaxValue;
        public bool FixedZone;
        public bool ResolvePartnerByName;
        public long AssignedAtMs;

        public bool IsGiver => string.Equals(Role, "giver", StringComparison.OrdinalIgnoreCase);

        public static GomTradeAssignment FromJson(JsonElement el)
        {
            var a = new GomTradeAssignment
            {
                SessionId = GomRuntimeConfig.Str(el, "session_id", ""),
                Role = GomRuntimeConfig.Str(el, "role", "giver"),
                PartnerCharId = GomRuntimeConfig.Int(el, "partner_char_id", 0),
                PartnerCharName = GomRuntimeConfig.Str(el, "partner_char_name", ""),
                MaxSlots = System.Math.Clamp(GomRuntimeConfig.Int(el, "max_slots", GomRuntimeConfig.MaxTradeSlots), 1, GomRuntimeConfig.MaxTradeSlots),
                MeetMapId = GomRuntimeConfig.Int(el, "meet_map_id", GomRuntimeConfig.MapRadaTrade),
                MeetZoneId = GomRuntimeConfig.Int(el, "meet_zone_id", -1),
                IsZonePicker = GomRuntimeConfig.Bool(el, "is_zone_picker", false),
                PreAction = GomRuntimeConfig.Str(el, "pre_action", "none"),
                TimeoutSec = System.Math.Clamp(GomRuntimeConfig.Int(el, "timeout_sec", 100), 30, 600),
                StrictCharLock = GomRuntimeConfig.Bool(el, "strict_char_lock", true),
                AssignedAtMs = Environment.TickCount64
            };
            a.MeetMapId = System.Math.Clamp(a.MeetMapId, 0, 255);
            if (el.ValueKind == JsonValueKind.Object && el.TryGetProperty("target_item_ids", out var ids) && ids.ValueKind == JsonValueKind.Array)
            {
                foreach (var it in ids.EnumerateArray())
                    if (it.TryGetInt32(out int tid) && tid >= 0 && !a.TargetItemIds.Contains(tid))
                        a.TargetItemIds.Add(tid);
            }
            return a;
        }
    }

    public readonly struct MatchedItemStat
    {
        public readonly int ItemId;
        public readonly string Name;
        public readonly int Qty;
        public readonly int Slots;

        public MatchedItemStat(int itemId, string name, int qty, int slots)
        {
            ItemId = itemId;
            Name = name ?? "";
            Qty = qty;
            Slots = slots;
        }
    }
}
