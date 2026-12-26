using System;
using System.Collections.Generic;
using System.Text.Json;
using Mod.Core;

namespace Mod.Gom
{
    public enum GomTradeSubState
    {
        Idle,
        PrepHome,
        NavMeetMap,
        FindOrJoinZone,
        RefreshHome,
        ApproachPartner,
        PutItems,
        WaitLockAndVerify,
        WaitComplete,
        VerifyingResult,
        ManualWait
    }

    /// <summary>
    /// Máy trạng thái giao dịch gom vật phẩm đa ID 1-1:
    /// - Khóa cứng PartnerCharId > 0 (cấm tuyệt đối fallback tìm/nhận theo tên nhân vật).
    /// - Tự rút đồ khớp ID từ Rương nhà (Acc Chuyển) & tự cất Rương khi đầy túi (Acc Nhận).
    /// - Lọc bỏ option 30 + bắt RX action=2 từ chối ô không thể GD.
    /// </summary>
    public sealed partial class GomTradeEngine
    {
        private const long PostArrivalZoneDelayMs = 2400L;
        private const long PostGroundedZoneDelayMs = 1200L;
        private const long ZoneSwitchRetryMs = 4500L;
        private const long ZoneListAskMs = 4500L;
        private const long GhostZoneTimeoutMs = 20000L;
        private const long InviteRefreshMs = 18000L;
        private const long PartnerMissingRefreshMs = 30000L;

        private readonly GomBridge _bridge;
        private GomTradeAssignment _active;
        private GomTradeSubState _sub = GomTradeSubState.Idle;
        private string _status = "";
        private long _subEnteredAt, _panelOpenedAt, _tradeClosedAt, _lastInviteAt, _firstInviteAt, _lastTeleAt, _lastPutAt, _lockSentAt, _arrivedMeetAt, _arrivedHomeAt, _lastChestProgressAt, _chestAt, _zoneAskAt, _zoneSwAt, _partnerSeenAt, _teleportStuckSinceAt, _mapEnteredAt, _groundedAt;
        private (int bagQ, int boxQ, int bagF, int boxF) _lastChestSig;
        private bool _sentArrived, _sentInvited, _sentLock, _sentConfirm, _friendLocked, _zoneLockedSent, _waitingZoneList, _chestMenuSent, _groundMoveFlushed;
        private int _putCursor, _putQtyTotal, _zoneTries, _inviteAttempts, _chestLastSlot = -1, _chestSlotTries, _pendingPickZone = -1, _queuedPickZone = -1, _lastSeenMapId = -1, _lastSeenZoneId = -1;
        private int _plannedQtyLeft;
        private SortedDictionary<int, int> _bagBeforeMap = new SortedDictionary<int, int>();
        private readonly List<(int arrIdx, sbyte uiIdx)> _putSlots = new List<(int, sbyte)>(GomRuntimeConfig.MaxTradeSlots);
        private readonly List<sbyte> _putSentUi = new List<sbyte>(GomRuntimeConfig.MaxTradeSlots);
        private readonly HashSet<int> _rejectedSlots = new HashSet<int>();
        private readonly HashSet<int> _chestSkipSlots = new HashSet<int>();

        public GomTradeEngine(GomBridge bridge) { _bridge = bridge; }
        public bool IsActive => _active != null && _sub != GomTradeSubState.Idle;
        public GomTradeSubState SubState => _sub;
        public string StatusText => _status;

		public void CapPendingLocalTrade(int maxPerTrade)
		{
			if (maxPerTrade > 0 && _active != null && _active.ResolvePartnerByName && _active.IsGiver
				&& _panelOpenedAt == 0 && _sub <= GomTradeSubState.ApproachPartner)
				_active.RadaPerTrade = System.Math.Min(_active.RadaPerTrade, maxPerTrade);
		}

		public static int WireQtyForOffer(int stackQty, int displayQty) => stackQty > 1 ? displayQty : 0;

		public void ResetPrePanelTimeout()
		{
			if (_active != null && _sub <= GomTradeSubState.ApproachPartner)
			{
				_active.AssignedAtMs = Environment.TickCount64;
				_subEnteredAt = _active.AssignedAtMs;
				_firstInviteAt = 0;
				_inviteAttempts = 0;
			}
		}

        /// <summary>
        /// KHÓA CỨNG CHARID: chỉ trả true khi PartnerCharId > 0 và inviterCharId == PartnerCharId.
        /// Cấm tuyệt đối fallback so theo tên nhân vật để triệt tiêu 100% rủi ro GD nhầm.
        /// </summary>
        public bool ShouldAcceptIncomingTrade(int inviterCharId)
        {
            var a = _active;
            if (a == null || inviterCharId <= 0 || a.PartnerCharId <= 0) return false;
            return inviterCharId == a.PartnerCharId;
        }

        public static bool VerifyOfferMultiPure(IList<int> targetIds, (int tplId, int qty)[] friendItems, out int totalQty, out string err)
        {
            totalQty = 0;
            err = "";
            if (friendItems == null || friendItems.Length == 0)
            {
                err = "Đối tác khóa rỗng";
                return false;
            }
            for (int i = 0; i < friendItems.Length; i++)
            {
                if (!GomInventory.IsTarget(friendItems[i].tplId, targetIds))
                {
                    err = "Vật phẩm ID " + friendItems[i].tplId + " không nằm trong danh sách gom";
                    return false;
                }
                totalQty += System.Math.Max(1, friendItems[i].qty);
            }
            if (totalQty <= 0) { err = "Số lượng = 0"; return false; }
            return true;
        }

        public void Assign(GomTradeAssignment a, GomRuntimeConfig cfg = null)
        {
            if (a == null || (a.PartnerCharId <= 0 && !(a.ResolvePartnerByName && a.FixedZone && a.IsGiver && !string.IsNullOrWhiteSpace(a.PartnerCharName))))
            {
                _status = "Từ chối phiên GD: thiếu PartnerCharId khóa cứng";
                return;
            }
            if (_active != null && _active.SessionId == a.SessionId && _sub != GomTradeSubState.Idle)
            {
                _active.MeetMapId = a.MeetMapId;
                _active.MeetZoneId = a.MeetZoneId;
                _active.IsZonePicker = a.IsZonePicker;
                return;
            }
            // Phòng thủ: nếu phiên cũ đang ở VerifyingResult khi có lệnh mới, đẩy bù InventorySynced trước khi Clear
            if (_sub == GomTradeSubState.VerifyingResult && cfg != null)
            {
                _bridge.SendInventorySynced(false, false, "trade_preempt_sync", cfg);
            }
            if (IsTradePanelOpen()) { SetSub(GomTradeSubState.ManualWait, "Khung GD đang mở — chờ đối phương xử lý"); return; }
            Clear(false);
            _active = a;
            bool needPrep = a.PreAction == "withdraw_items" || a.PreAction == "store_items";
            string prepLabel = a.PreAction == "withdraw_items" ? "Về nhà rút đồ từ rương" : "Về nhà cất đồ vào rương";
            SetSub(needPrep ? GomTradeSubState.PrepHome : GomTradeSubState.NavMeetMap, needPrep ? prepLabel : ("Ra điểm hẹn M" + a.MeetMapId));
        }

        public void OnZoneUpdate(JsonElement data)
        {
            if (_active == null || data.ValueKind != JsonValueKind.Object) return;
            string sid = GomRuntimeConfig.Str(data, "session_id", "");
            if (!string.IsNullOrEmpty(sid) && sid != _active.SessionId) return;
            int nm = GomRuntimeConfig.Int(data, "meet_map_id", _active.MeetMapId);
            if (nm >= 0 && nm <= 255) _active.MeetMapId = nm;
            _active.MeetZoneId = GomRuntimeConfig.Int(data, "meet_zone_id", -1);
            _zoneTries = 0;
            _waitingZoneList = false;
            if (_sub == GomTradeSubState.ApproachPartner && _active.MeetZoneId >= 0 && TileMap.zoneID != _active.MeetZoneId)
                SetSub(GomTradeSubState.FindOrJoinZone, "Sang khu hẹn K" + _active.MeetZoneId);
        }

        public void OnCancelCommand(string sid, string reason)
        {
            if (_active == null) return;
            if (!string.IsNullOrEmpty(sid) && sid != _active.SessionId) return;
            Abort(string.IsNullOrEmpty(reason) ? "Hủy theo lệnh QLTK" : reason, false);
        }

        public void OnTradeEvent(sbyte action, int playerId, int friendMoney)
        {
            if (action == 0)
            {
                if (ShouldAcceptIncomingTrade(playerId))
                {
                    try { GameCanvas.endDlg(); } catch { }
                    try { Service.gI().giaodich(1, playerId, -1, -1); } catch { }
                }
                return;
            }
            if (action == 1)
            {
                if (_active == null || !ShouldAcceptIncomingTrade(playerId))
                {
                    SetSub(GomTradeSubState.ManualWait, "Sai đối tác — chờ đối phương đóng GD");
                    return;
                }
                _panelOpenedAt = Environment.TickCount64;
                _sentLock = _sentConfirm = _friendLocked = false;
                _putCursor = _putQtyTotal = 0;
                _plannedQtyLeft = System.Math.Max(1, _active.RadaPerTrade);
                _putSlots.Clear();
                _putSentUi.Clear();
                _rejectedSlots.Clear();
                _bagBeforeMap = GomInventory.SnapshotBagCounts(GameOps.Me?.arrItemBag, _active.TargetItemIds);
                _bridge.SendTradeProgress(_active.SessionId, "accepted", 0, null, 0, 0, 0, 0, 0, 0, 0, "");
                if (_active.IsGiver)
                {
                    int cap = System.Math.Clamp(_active.MaxSlots, 1, GomRuntimeConfig.MaxTradeSlots);
                    GomInventory.FindMatchedBagSlots(GameOps.Me?.arrItemBag, _active.TargetItemIds, _rejectedSlots, cap, _putSlots);
                    if (_putSlots.Count == 0) { Abort("Không còn vật phẩm hợp lệ trong hành trang", true); return; }
                    SetSub(GomTradeSubState.PutItems, "Bỏ " + _putSlots.Count + " ô vật phẩm vào GD");
                }
                else SetSub(GomTradeSubState.WaitLockAndVerify, "Chờ #" + _active.PartnerCharId + " khóa GD");
            }
            else if (action == 2)
            {
                // Server từ chối ô indexUI (không thể giao dịch)
                _rejectedSlots.Add(playerId);
            }
            else if (action == 6)
            {
                if (_active != null) _friendLocked = true;
            }
            else if (action == 7)
            {
                if (_active != null && _panelOpenedAt > 0 && _sub != GomTradeSubState.VerifyingResult)
                {
                    _tradeClosedAt = Environment.TickCount64;
                    SetSub(GomTradeSubState.VerifyingResult, "Đối soát tồn kho sau GD");
                }
            }
        }

        public void Abort(string reason, bool notifyGo)
        {
            string sid = _active?.SessionId ?? "";
            if (IsTradePanelOpen()) { SetSub(GomTradeSubState.ManualWait, reason + " — chờ đối phương xử lý"); return; }
            if (notifyGo && !string.IsNullOrEmpty(sid))
                _bridge.SendTradeProgress(sid, "cancelled", 0, null, 0, 0, 0, 0, 0, 0, 0, reason);
            Clear(false);
            _status = reason ?? "Đã hủy GD";
        }

        public void Tick(long now, GomRuntimeConfig cfg)
        {
            TrackMapZoneChange(now);
            if (_active == null || _sub == GomTradeSubState.Idle) return;
            if (_sub == GomTradeSubState.ManualWait)
            {
                if (!IsTradePanelOpen())
                {
                    if (_panelOpenedAt > 0)
                    {
                        _tradeClosedAt = now;
                        SetSub(GomTradeSubState.VerifyingResult, "Đối soát sau khi khung GD đóng");
                    }
                    else Clear(false);
                }
                return;
            }
            if (_active.AssignedAtMs > 0 && now - _active.AssignedAtMs > (long)_active.TimeoutSec * 1000L)
            {
                Abort("Quá hạn phiên GD (" + _active.TimeoutSec + "s)", true);
                return;
            }
            if (_panelOpenedAt > 0 && _sub >= GomTradeSubState.PutItems && _sub <= GomTradeSubState.WaitComplete && now - _panelOpenedAt > 35000L)
            {
                Abort("Treo bảng GD quá 35s", true);
                return;
            }
            switch (_sub)
            {
                case GomTradeSubState.PrepHome: TickPrepHome(now, cfg); break;
                case GomTradeSubState.NavMeetMap: TickNavMeetMap(now); break;
                case GomTradeSubState.FindOrJoinZone: TickFindOrJoinZone(now); break;
                case GomTradeSubState.RefreshHome: TickRefreshHome(now); break;
                case GomTradeSubState.ApproachPartner: TickApproachPartner(now); break;
                case GomTradeSubState.PutItems: TickPutItems(now); break;
                case GomTradeSubState.WaitLockAndVerify: TickWaitLockAndVerify(now); break;
                case GomTradeSubState.WaitComplete:
                    if (now - _subEnteredAt > 12000L) Abort("Quá 12s chưa đóng GD", true);
                    break;
                case GomTradeSubState.VerifyingResult: TickVerifyResult(now, cfg); break;
            }
        }

        private void TickPutItems(long now)
        {
            if (!IsTradePanelOpen()) { if (now - _panelOpenedAt > 3000L) Abort("Bảng GD đóng bất ngờ", true); return; }
            if (_putCursor >= _putSlots.Count || _plannedQtyLeft <= 0)
            {
                // Chờ 350ms sau lần bỏ cuối để kịp nhận gói cmd -86 action=2 từ chối ô (nếu có)
                if (_lastPutAt > 0 && now - _lastPutAt < 350L) return;
                int validPut = 0;
                for (int i = 0; i < _putSentUi.Count; i++)
                    if (!_rejectedSlots.Contains(_putSentUi[i])) validPut++;
                if (validPut == 0)
                {
                    Abort("Toàn bộ vật phẩm bị server từ chối GD", true);
                    return;
                }
                _bridge.SendTradeProgress(_active.SessionId, "items_put", _putQtyTotal, null, 0, 0, 0, 0, 0, 0, 0, "");
                SetSub(GomTradeSubState.WaitLockAndVerify, "Đã bỏ " + validPut + " ô -> Khóa GD");
                return;
            }
            if (now - _lastPutAt < 350L) return;
            Item[] bag = GameOps.Me?.arrItemBag;
            if (bag == null) return;
            var (arrIdx, uiIdx) = _putSlots[_putCursor++];
            if (_rejectedSlots.Contains(uiIdx)) return;
            if (arrIdx < 0 || arrIdx >= bag.Length || bag[arrIdx]?.template == null) return;
            if (!GomInventory.IsTarget(bag[arrIdx].template.id, _active.TargetItemIds)) return;
            int displayQty = System.Math.Min(_plannedQtyLeft, System.Math.Max(1, bag[arrIdx].quantity));
            // Khớp Panel.cs: đồ lẻ gửi wireQty = 0; đồ xếp chồng gửi đúng phần còn được phép giao.
            int wireQty = WireQtyForOffer(bag[arrIdx].quantity, displayQty);
            _lastPutAt = now;
            _putSentUi.Add(uiIdx);
            _putQtyTotal += displayQty;
            _plannedQtyLeft -= displayQty;
            Service.gI().giaodich(2, -1, uiIdx, wireQty);
            _status = "Bỏ ô " + _putSentUi.Count + "/" + _putSlots.Count + " (ID " + bag[arrIdx].template.id + " x" + displayQty + ")";
        }

        private void TickWaitLockAndVerify(long now)
        {
            if (!IsTradePanelOpen()) { if (now - _panelOpenedAt > 3000L) Abort("Bảng GD đóng trước khi khóa", true); return; }
            bool partnerLocked = _friendLocked || (GameCanvas.panel?.isFriendLock == true) || (GameCanvas.panel2?.isFriendLock == true);
            if (!_sentLock)
            {
                if (!_active.IsGiver)
                {
                    // Acc Nhận chỉ khóa SAU KHI đối tác đã khóa và kiểm tra 100% vật phẩm khớp TargetItemIds
                    if (!partnerLocked) { _status = "Chờ #" + _active.PartnerCharId + " bỏ đồ & khóa GD"; return; }
                    if (!VerifyCurrentFriendOffer(out string preErr)) { Abort(preErr, true); return; }
                }
                else if (now - _subEnteredAt < 350L) return;
                _sentLock = true;
                _lockSentAt = now;
                if (GameCanvas.panel != null) GameCanvas.panel.isLock = true;
                Service.gI().giaodich(5, -1, -1, -1);
                _bridge.SendTradeProgress(_active.SessionId, "locked", _putQtyTotal, null, 0, 0, 0, 0, 0, 0, 0, "");
                _status = "Đã khóa GD — chờ đối tác";
                return;
            }
            if (!partnerLocked) return;
            if (!_sentConfirm && now - _lockSentAt >= 300L)
            {
                if (!_active.IsGiver && !VerifyCurrentFriendOffer(out string err))
                {
                    Abort(err, true);
                    return;
                }
                _sentConfirm = true;
                if (GameCanvas.panel != null) GameCanvas.panel.isAccept = true;
                Service.gI().giaodich(7, -1, -1, -1);
                _bridge.SendTradeProgress(_active.SessionId, "confirmed", _putQtyTotal, null, 0, 0, 0, 0, 0, 0, 0, "");
                SetSub(GomTradeSubState.WaitComplete, "Đã xác nhận GD");
            }
        }

        private bool VerifyCurrentFriendOffer(out string err)
        {
            MyVector v = (GameCanvas.panel2?.vFriendGD != null && GameCanvas.panel2.vFriendGD.size() > 0) ? GameCanvas.panel2.vFriendGD : GameCanvas.panel?.vFriendGD;
            var list = new List<(int, int)>();
            if (v != null)
                for (int i = 0; i < v.size(); i++)
                    if (v.elementAt(i) is Item it && it.template != null) list.Add((it.template.id, it.quantity));
            return VerifyOfferMultiPure(_active.TargetItemIds, list.ToArray(), out _, out err);
        }

        private void TickVerifyResult(long now, GomRuntimeConfig cfg)
        {
            var bagAfterMap = GomInventory.SnapshotBagCounts(GameOps.Me?.arrItemBag, _active.TargetItemIds);
            var items = GomInventory.DiffTransferred(_bagBeforeMap, bagAfterMap, _active.IsGiver, out int delta);
            GomInventory.CountMatched(GameOps.Me?.arrItemBag, _active.TargetItemIds, out int bagQty, out int bagSlots);
            GomInventory.CountMatched(GameOps.Me?.arrItemBox, _active.TargetItemIds, out int boxQty, out int boxSlots);
            int bagFree = GomInventory.CountFreeSlots(GameOps.Me?.arrItemBag);
            int boxFree = GomInventory.CountFreeSlots(GameOps.Me?.arrItemBox);

            long minWait = _active.IsGiver ? 450L : 1100L;
            long maxWait = _active.IsGiver ? 1500L : 1900L;
            if (now - _tradeClosedAt < minWait) return;
            if (delta == 0 && now - _tradeClosedAt < maxWait) return;

            if (delta > 0)
            {
                _bridge.SendTradeProgress(
                    _active.SessionId, "completed", delta, items,
                    _active.IsGiver ? bagQty : 0, _active.IsGiver ? boxQty : 0, _active.IsGiver ? bagFree : 0,
                    _active.IsGiver ? 0 : bagQty, _active.IsGiver ? 0 : boxQty, _active.IsGiver ? 0 : bagFree, _active.IsGiver ? 0 : boxFree,
                    "Hoàn tất GD gom vật phẩm",
                    _active.IsGiver ? bagSlots : 0, _active.IsGiver ? boxSlots : 0, _active.IsGiver ? 0 : bagSlots, _active.PartnerCharId);
                _bridge.SendInventorySynced(false, false, "trade_completed", cfg);
                _status = "GD xong (" + delta + " món)";
            }
            else
            {
                _bridge.SendTradeProgress(_active.SessionId, "cancelled", 0, null, 0, 0, 0, 0, 0, 0, 0, "Không đổi tồn kho sau GD");
                if (_active.ResolvePartnerByName && _active.FixedZone && _active.IsGiver && (bagQty > 0 || boxQty > 0))
                {
                    var retry = _active;
                    retry.AssignedAtMs = now;
                    retry.PreAction = boxQty > 0 && bagQty < retry.RadaPerTrade && bagFree > 0 ? "withdraw_items" : "none";
                    Clear(false);
                    Assign(retry, cfg);
                    return;
                }
            }
            Clear(false);
        }

        private static bool IsTradePanelOpen() => GameCanvas.panel != null && GameCanvas.panel.isShow && GameCanvas.panel.type == Panel.TYPE_GIAODICH;

        private void SetSub(GomTradeSubState next, string status) { _sub = next; _subEnteredAt = Environment.TickCount64; _status = status; }

        private void Clear(bool closePanel)
        {
            _active = null;
            _sub = GomTradeSubState.Idle;
            _panelOpenedAt = _tradeClosedAt = _arrivedHomeAt = _lastChestProgressAt = _zoneSwAt = _partnerSeenAt = _teleportStuckSinceAt = _groundedAt = _firstInviteAt = _lastInviteAt = 0;
            _inviteAttempts = 0;
            _lastChestSig = default;
            _sentArrived = _sentInvited = _sentLock = _sentConfirm = _friendLocked = _zoneLockedSent = _waitingZoneList = _chestMenuSent = _groundMoveFlushed = false;
            _chestLastSlot = -1;
            _chestSlotTries = 0;
            _pendingPickZone = -1;
            _queuedPickZone = -1;
            _putSlots.Clear();
            _putSentUi.Clear();
            _rejectedSlots.Clear();
            _chestSkipSlots.Clear();
        }
    }
}
