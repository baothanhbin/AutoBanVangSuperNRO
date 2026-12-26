using System;
using System.Text.Json;
using Mod.Core;
using ModKit;

namespace Mod.Gom
{
    /// <summary>
    /// Điều phối tổng phía Client .NET 10 cho Auto Gom Vật Phẩm Theo ID (2 vai: receiver | sender).
    /// </summary>
    public sealed class GomEngine
    {
        private readonly GomBridge _bridge;
        public GomRuntimeConfig Config = new GomRuntimeConfig();
        public readonly GomTradeEngine Trade;
		public bool AutoEnabled { get; private set; } = true;
		public int TradeLimit { get; private set; } = int.MaxValue;

        public string FsmState { get; private set; } = "INIT";
        public string StatusText { get; private set; } = "Khởi tạo...";

        private bool _initialSyncSent;
        private bool _seenBoxNonNull;
        private bool _syncRequested;
        private bool _captchaRetryRequested;
        private long _inGameSinceMs;
        private long _lastSyncAt;
        private long _lastReviveAt;
        private long _lastBeanAt;
        private long _doneStopAt;
        private long _lastLocalAssignAt;
		private bool _bridgeReadyLastTick;
        private int _localRound;

        public GomEngine(GomBridge bridge)
        {
            _bridge = bridge;
            Trade = new GomTradeEngine(bridge);
        }

        public bool ConsumeCaptchaRetryRequested()
        {
            if (!_captchaRetryRequested) return false;
            _captchaRetryRequested = false;
            return true;
        }

        public void ApplyConfigJson(JsonElement data)
        {
            var prevIds = new System.Collections.Generic.List<int>(Config.TargetItemIds);
            bool prevScanBox = Config.ScanBox;
            string prevPartner = Config.PartnerName;
            int prevQty = Config.RadaPerTrade, prevMap = Config.MeetMapId, prevZone = Config.MeetZoneId;
            Config.ApplyJson(data);
			SetAutoEnabled(!Config.AutoPauseRequested);
            ModConfig.GameSpeed = Config.GameSpeed;
            _captchaRetryRequested = true;

            bool changed = prevScanBox != Config.ScanBox || prevIds.Count != Config.TargetItemIds.Count;
            if (!changed)
            {
                for (int i = 0; i < prevIds.Count; i++)
                    if (prevIds[i] != Config.TargetItemIds[i]) { changed = true; break; }
            }
            if (Trade.IsActive && (changed || prevPartner != Config.PartnerName || prevQty != Config.RadaPerTrade || prevMap != Config.MeetMapId || prevZone != Config.MeetZoneId))
                Trade.OnCancelCommand("", "Đã đổi cấu hình giao dịch");
            if (changed || !Trade.IsActive) _syncRequested = true;
        }

        public bool HasPendingDoneStop => _doneStopAt > 0;

        public void AssignTrade(GomTradeAssignment a)
        {
            if (!string.IsNullOrWhiteSpace(Config.PartnerName)) return;
            _doneStopAt = 0;
            Trade.Assign(a, Config);
        }

        public void HandlePostTradeAction(string action)
        {
            if (action == "done_stop" || action == "sleep")
            {
                SetState("DONE", "Hoàn tất — đóng tab");
                _doneStopAt = Environment.TickCount64 + 700L;
            }
            else if (action == "stay_for_next")
            {
                SetState("WAITING_NEXT", "Đợi lượt GD kế tiếp...");
            }
            else
            {
                SetState("STANDBY", "Sẵn sàng gom vật phẩm");
            }
        }

        public void RequestInventorySync() => _syncRequested = true;

		public void SetAutoEnabled(bool enabled)
		{
			if (enabled && !AutoEnabled) Trade.ResetPrePanelTimeout();
			AutoEnabled = enabled;
			Config.AutoPauseRequested = !enabled;
		}

		public static int EffectiveTradeQty(int configuredQty, int maxPerTrade) =>
			System.Math.Min(System.Math.Max(1, configuredQty), System.Math.Max(0, maxPerTrade));

		public void SetTradeLimit(int maxPerTrade)
		{
			TradeLimit = System.Math.Max(0, maxPerTrade);
			Trade.CapPendingLocalTrade(TradeLimit);
		}
        public void OnZoneListReceived() => Trade.OnZoneListReceived();

        public void OnDisconnected()
        {
            _initialSyncSent = false;
            _seenBoxNonNull = false;
            _syncRequested = false;
            _inGameSinceMs = 0;
            _doneStopAt = 0;
			_bridgeReadyLastTick = false;
            Trade.OnCancelCommand("", "Mất kết nối máy chủ");
        }

        public void Tick(long now)
        {
            if (_doneStopAt > 0 && now >= _doneStopAt)
            {
                try { GameApplication.exit(); } catch { }
                return;
            }
            if (!GameOps.InGame)
            {
                _inGameSinceMs = 0;
                SetState("LOGIN", "Đang đăng nhập...");
                return;
            }
            if (_inGameSinceMs == 0) _inGameSinceMs = now;
			bool bridgeReady = _bridge.IsConnected;
			if (bridgeReady && !_bridgeReadyLastTick) Trade.ResetPrePanelTimeout();
			_bridgeReadyLastTick = bridgeReady;
            if (Config.Paused)
            {
                SetState("PAUSED", "Đang tạm dừng");
                return;
            }

            Char me = GameOps.Me;
            if (me == null) return;

            // Survival(20): Chết về nhà miễn phí; HP thấp ăn đậu
            if (me.isDie || me.cHP <= 0)
            {
                if (now - _lastReviveAt >= 2000L)
                {
                    _lastReviveAt = now;
                    try { Service.gI().returnTownFromDead(); } catch { }
                }
                SetState("REVIVE", "Về nhà hồi sinh miễn phí...");
                return;
            }
            if (me.cHPFull > 0 && me.cHP * 100 / me.cHPFull < 25 && now - _lastBeanAt >= 4000L)
            {
                _lastBeanAt = now;
                try { GameScr.gI()?.doUseHP(); } catch { }
            }

            // Tự quét Hành trang + Rương sau khi IPC đã kết nối & nhận đủ cmd -36 (arrItemBag) + cmd -35 (arrItemBox, hoặc chờ tối đa 3s sau khi vào world)
            if (_bridge.IsConnected && me.charID > 0 && !Char.isLoadingMap)
            {
                bool boxReady = me.arrItemBox != null || (_inGameSinceMs > 0 && now - _inGameSinceMs >= 3000L);
                bool needInit = !_initialSyncSent && me.arrItemBag != null && boxReady;
                if (_initialSyncSent && !_seenBoxNonNull && me.arrItemBox != null)
                {
                    _seenBoxNonNull = true;
                    _syncRequested = true;
                }
                if (needInit || (_syncRequested && now - _lastSyncAt >= 1200L))
                {
                    _initialSyncSent = true;
                    if (me.arrItemBox != null) _seenBoxNonNull = true;
                    _syncRequested = false;
                    _lastSyncAt = now;
                    GomInventory.CountMatched(me.arrItemBag, Config.TargetItemIds, out int bq, out _);
                    GomInventory.CountMatched(me.arrItemBox, Config.TargetItemIds, out int xq, out _);
                    if (needInit) CrashDiagnostics.Mark("inventory item_ids bag=" + GomInventory.DescribeSlots(me.arrItemBag) + " box=" + GomInventory.DescribeSlots(me.arrItemBox));
                    int bagFree = GomInventory.CountFreeSlots(me.arrItemBag);
                    bool blocked = !Config.IsReceiver && Config.ScanBox && bq == 0 && xq > 0 && bagFree == 0;
                    _bridge.SendInventorySynced(false, blocked, needInit ? "initial_sync" : "resync", Config);
                }
            }

            // Task(80): Chạy TradeEngine gom vật phẩm 1-1
            if ((!AutoEnabled || !bridgeReady) && (!Trade.IsActive || Trade.SubState <= GomTradeSubState.ApproachPartner))
            {
				SetState("AUTO_PAUSED", !AutoEnabled ? "Đã dừng auto — game vẫn mở" : "Chờ kết nối tool — chưa mời GD");
                return;
            }
            Trade.Tick(now, Config);
            if (Trade.IsActive)
            {
                string tag = Trade.SubState == GomTradeSubState.PrepHome || Trade.SubState == GomTradeSubState.RefreshHome ? "PREP_HOME"
                    : (Trade.SubState == GomTradeSubState.NavMeetMap || Trade.SubState == GomTradeSubState.FindOrJoinZone ? "MEET_NAV" : "TRADE_EXEC");
                SetState(tag, Trade.StatusText);
                return;
            }
			if (!AutoEnabled || !bridgeReady)
			{
				SetState("AUTO_PAUSED", !AutoEnabled ? "Đã dừng auto — game vẫn mở" : "Chờ kết nối tool — chưa mời GD");
				return;
			}

            // Chế độ rada một tài khoản: giao dịch trực tiếp với CharID do người dùng nhập.
            if (!Config.IsReceiver && !string.IsNullOrWhiteSpace(Config.PartnerName))
            {
                if (!_initialSyncSent || now - _lastLocalAssignAt < 5000L) return;
				int tradeQty = EffectiveTradeQty(Config.RadaPerTrade, TradeLimit);
				if (tradeQty == 0) { SetState("AUTO_PAUSED", "Đã đạt mục tiêu rada"); return; }
                GomInventory.CountMatched(me.arrItemBag, Config.TargetItemIds, out int bagQty, out _);
                GomInventory.CountMatched(me.arrItemBox, Config.TargetItemIds, out int boxQty, out _);
                if (bagQty == 0 && boxQty == 0) { SetState("DONE", "Đã hết vật phẩm ID " + Config.TargetItemIds[0] + " trong túi và rương"); return; }
                if (bagQty == 0 && GomInventory.CountFreeSlots(me.arrItemBag) == 0)
                { SetState("BAG_FULL", "Túi đầy, cần chừa ô để rút vật phẩm từ rương"); return; }
                _lastLocalAssignAt = now;
                Trade.Assign(new GomTradeAssignment {
                    SessionId = "rada-local-" + (++_localRound),
                    Role = "giver",
                    PartnerCharName = Config.PartnerName,
                    ResolvePartnerByName = true,
                    TargetItemIds = new System.Collections.Generic.List<int>(Config.TargetItemIds),
                    RadaPerTrade = tradeQty,
                    MeetMapId = Config.MeetMapId,
                    MeetZoneId = Config.MeetZoneId,
                    FixedZone = true,
                    PreAction = boxQty > 0 && bagQty < tradeQty && GomInventory.CountFreeSlots(me.arrItemBag) > 0 ? "withdraw_items" : "none",
                    TimeoutSec = System.Math.Max(300, Config.TradeTimeoutSec),
                    StrictCharLock = true
                }, Config);
                SetState("TRADE_EXEC", Trade.StatusText);
                return;
            }

            // Idle(100): Acc Nhận chủ động đứng ở điểm hẹn chờ gom; Acc Chuyển chờ QLTK phân lượt
            if (Config.IsReceiver)
            {
                if (TileMap.mapID != Config.MeetMapId && me.charID > 0)
                {
                    if (!MapRouter.Instance.IsBusy) MapRouter.Instance.GoTo(Config.MeetMapId);
                    SetState("MEET_NAV", "Di chuyển tới điểm hẹn M" + Config.MeetMapId);
                }
                else
                {
                    Trade.EnsureGroundedIdle(now);
                    SetState("STANDBY", "Đứng kho chờ gom (CharID #" + me.charID + ")");
                }
            }
            else
            {
                Trade.EnsureGroundedIdle(now);
                GomInventory.CountMatched(me.arrItemBag, Config.TargetItemIds, out int bq, out _);
                GomInventory.CountMatched(me.arrItemBox, Config.TargetItemIds, out int xq, out _);
                SetState("QUEUE_WAIT", "Chờ lượt xả đồ (túi:" + bq + " · rương:" + xq + ")");
            }
        }

        private void SetState(string state, string text)
        {
            FsmState = state;
            StatusText = text ?? "";
        }
    }
}
