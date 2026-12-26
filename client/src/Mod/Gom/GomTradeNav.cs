using System;
using System.Collections.Generic;
using Mod.Core;

namespace Mod.Gom
{
    /// <summary>
    /// Phần điều hướng, thao tác Rương nhà, hạ cánh sau đổi khu/Capsule, chọn khu vắng và áp sát đối tác của GomTradeEngine.
    /// </summary>
    public sealed partial class GomTradeEngine
    {
        /// <summary>
        /// Tính tọa độ áp sát đối tác đồng nhất giữa bước di chuyển và kiểm tra tới nơi (chống kẹt vô tận khi đối tác treo trên trời).
        /// </summary>
        public static (int dstX, int dstY, bool waitLanding) ComputeApproachTarget(
            int partnerX, int partnerY, int partnerFloorY, bool partnerTeleporting, long elapsedSeenMs)
        {
            bool inSky = partnerTeleporting || partnerY <= 24;
            bool hovering = System.Math.Abs(partnerFloorY - partnerY) > 40;
            bool waitLanding = (inSky || hovering) && elapsedSeenMs < 4000L;
            if (!hovering || waitLanding)
                return (partnerX, partnerFloorY, inSky && waitLanding);
            return (partnerX, partnerY, false);
        }

        /// <summary>
        /// Chỉ cho phép gửi lệnh đổi khu sau khi hạ cánh vững và đủ thời gian ổn định map sau Capsule (chống lag map không hiện người).
        /// </summary>
        public static bool IsZoneSwitchSettled(long nowMs, long mapEnteredAtMs, long groundedAtMs)
        {
            if (groundedAtMs <= 0) return false;
            long sinceMap = mapEnteredAtMs > 0 ? (nowMs - mapEnteredAtMs) : PostArrivalZoneDelayMs;
            if (sinceMap < PostArrivalZoneDelayMs) return false;
            if (mapEnteredAtMs > 0 && sinceMap < 6000L && nowMs - groundedAtMs < PostGroundedZoneDelayMs) return false;
            return true;
        }

        public static bool ShouldRefreshMeetRoute(long nowMs, long approachEnteredAtMs, long firstInviteAtMs, int inviteAttempts)
        {
            if (firstInviteAtMs > 0)
                return inviteAttempts >= 3 && nowMs - firstInviteAtMs >= InviteRefreshMs;
            return approachEnteredAtMs > 0 && nowMs - approachEnteredAtMs >= PartnerMissingRefreshMs;
        }

        public void OnZoneListReceived()
        {
            if (!_waitingZoneList || _active == null) return;
            _waitingZoneList = false;
            try
            {
                if (GameCanvas.panel != null && GameCanvas.panel.isShow && GameCanvas.panel.type == Panel.TYPE_ZONE)
                    GameCanvas.panel.hide();
            }
            catch { }
            var scr = GameScr.gI();
            if (scr?.zones == null || scr.numPlayer == null) return;
            int len = System.Math.Min(scr.zones.Length, scr.numPlayer.Length);
            int best = -1, minPl = int.MaxValue;
            int fallback = -1, fbMinPl = int.MaxValue;
            for (int i = 0; i < len; i++)
            {
                int zid = scr.zones[i];
                int np = scr.numPlayer[i];
                int mp = (scr.maxPlayer != null && i < scr.maxPlayer.Length) ? scr.maxPlayer[i] : 15;
                if (mp > 0 && np >= mp - 1) continue;
                if (zid >= 0 && np < fbMinPl) { fbMinPl = np; fallback = zid; }
                if (zid < 2) continue;
                if (np == 0) { best = zid; break; }
                if (np < minPl) { minPl = np; best = zid; }
            }
            if (best < 0) best = fallback;
            // Không bắn requestChangeZone ngay trong RX callback — xếp hàng để TickFindOrJoinZone gửi sau khi đã hạ cánh & ổn định map
            if (best >= 0) _queuedPickZone = best;
        }

        /// <summary>
        /// Đảm bảo nhân vật đã hạ cánh an toàn xuống mặt đất sau khi đổi khu / bay Capsule (chống treo trên trời cy <= 10).
        /// Không bao giờ gọi TeleportTo / SuspendPhysicsFor trong lúc tàu Teleport đang hạ cánh (me.isTeleport == true).
        /// </summary>
        public bool EnsureGroundedIdle(long now)
        {
            TrackMapZoneChange(now);
            return EnsureGrounded(now);
        }

        private void TrackMapZoneChange(long now)
        {
            if (Char.isLoadingMap || Char.ischangingMap) return;
            if (TileMap.mapID != _lastSeenMapId || TileMap.zoneID != _lastSeenZoneId)
            {
                _lastSeenMapId = TileMap.mapID;
                _lastSeenZoneId = TileMap.zoneID;
                _mapEnteredAt = now;
                _groundedAt = 0;
                _groundMoveFlushed = false;
            }
        }

        private bool EnsureGrounded(long now)
        {
            Char me = GameOps.Me;
            if (me == null || Char.isLoadingMap || Char.ischangingMap || me.isUsePlane) return false;
            if (me.isTeleport)
            {
                bool hasMyPod = false;
                if (Teleport.vTeleport != null)
                {
                    for (int i = 0; i < Teleport.vTeleport.size(); i++)
                    {
                        if (Teleport.vTeleport.elementAt(i) is Teleport tp && tp.isMe) { hasMyPod = true; break; }
                    }
                }
                if (_teleportStuckSinceAt == 0) _teleportStuckSinceAt = now;
                if (!hasMyPod || now - _teleportStuckSinceAt > 6000L)
                {
                    me.isTeleport = false;
                    me.statusMe = 4;
                    _teleportStuckSinceAt = 0;
                }
                return false;
            }
            _teleportStuckSinceAt = 0;
            if (TileMap.isInAirMap() || TileMap.pxh <= 48) return true;

            int floorY = GameOps.FindFloorY(me.cx, System.Math.Max(24, me.cy));
            bool inSky = me.cy <= 24 || (floorY > me.cy && floorY - me.cy > 24);
            if (!inSky) return true;

            if (now - _lastTeleAt >= 200L)
            {
                _lastTeleAt = now;
                int safeX = System.Math.Clamp(me.cx, 24, System.Math.Max(24, TileMap.pxw - 24));
                GameOps.TeleportTo(safeX, floorY, snapFloor: false, maxHopPx: 96);
            }
            return false;
        }

        private void TickPrepHome(long now, GomRuntimeConfig cfg)
        {
            int home = 21 + (GameOps.Me != null ? System.Math.Clamp(GameOps.Me.cgender, 0, 2) : 0);
            if (TileMap.mapID != home)
            {
                _arrivedHomeAt = 0;
                _chestMenuSent = false;
                _chestSkipSlots.Clear();
                _chestLastSlot = -1;
                _chestSlotTries = 0;
                if (!MapRouter.Instance.IsBusy) MapRouter.Instance.GoTo(home);
                _status = "Về nhà thao tác rương";
                return;
            }
            if (!EnsureGrounded(now)) { _status = "Chờ ổn định tại nhà..."; return; }

            Char me = GameOps.Me;
            // Áp sát NPC 3 (Rương đồ) & mở rương 1 lần để TeaMobi đồng bộ mới nhất arrItemBox + mở phiên rương server-side
            if (!_chestMenuSent)
            {
                Npc chestNpc = GameOps.FindNpc(3);
                if (chestNpc != null && me != null)
                {
                    if (System.Math.Abs(me.cx - chestNpc.cx) > 55 || System.Math.Abs(me.cy - chestNpc.cy) > 55)
                    {
                        if (now - _lastTeleAt >= 200L)
                        {
                            _lastTeleAt = now;
                            GameOps.TeleportTo(chestNpc.cx, chestNpc.cy, snapFloor: true, maxHopPx: 96);
                        }
                        _status = "Đi tới Rương đồ tại nhà...";
                        return;
                    }
                    _chestMenuSent = true;
                    _chestAt = now;
                    try { Service.gI().charMove(); } catch { }
                    try { Service.gI().openMenu(3); } catch { }
                    _status = "Mở Rương đồ kiểm tra vật phẩm...";
                    return;
                }
                _chestMenuSent = true;
            }
            if (GameCanvas.menu != null && GameCanvas.menu.showMenu)
            {
                if (!GameOps.SelectMenuContains("ruong", "mo")) GameOps.SelectMenuIndex(0);
                _chestAt = now;
                return;
            }

            GomInventory.CountMatched(me?.arrItemBag, _active.TargetItemIds, out int curBagQ, out _);
            GomInventory.CountMatched(me?.arrItemBox, _active.TargetItemIds, out int curBoxQ, out _);
            var sig = (curBagQ, curBoxQ, GomInventory.CountFreeSlots(me?.arrItemBag), GomInventory.CountFreeSlots(me?.arrItemBox));
            if (_arrivedHomeAt == 0)
            {
                _arrivedHomeAt = now;
                _lastChestProgressAt = now;
                _lastChestSig = sig;
            }
            else if (sig != _lastChestSig)
            {
                _lastChestSig = sig;
                _lastChestProgressAt = now;
                _chestLastSlot = -1;
                _chestSlotTries = 0;
            }
            bool timedOut = now - _arrivedHomeAt > 35000L || now - _lastChestProgressAt > 9000L;
            if (!timedOut)
            {
                if (now - _chestAt < 650L) return;
                _chestAt = now;

                if (_active.PreAction == "withdraw_items")
                {
                    if (GomInventory.CountFreeSlots(me?.arrItemBag) > 0)
                    {
                        int slot = PickNextChestSlot(me?.arrItemBox, _active.TargetItemIds);
                        if (slot >= 0)
                        {
                            Service.gI().getItem(0, (sbyte)slot);
                            _status = "Rút đồ từ rương ô #" + slot + "...";
                            return;
                        }
                    }
                }
                else if (_active.PreAction == "store_items")
                {
                    if (GomInventory.CountFreeSlots(me?.arrItemBox) > 0)
                    {
                        int slot = PickNextChestSlot(me?.arrItemBag, _active.TargetItemIds);
                        if (slot >= 0)
                        {
                            Service.gI().getItem(1, (sbyte)slot);
                            _status = "Cất đồ vào rương ô #" + slot + "...";
                            return;
                        }
                    }
                }
            }
            try
            {
                if (GameCanvas.panel != null && GameCanvas.panel.isShow && GameCanvas.panel.type == 2)
                    GameCanvas.panel.hide();
            }
            catch { }
            _bridge.SendInventorySynced(false, false, timedOut ? "prep_timeout" : ("prep_" + _active.PreAction), cfg);
            if (_active.PreAction == "withdraw_items")
            {
                GomInventory.CountMatched(me?.arrItemBag, _active.TargetItemIds, out int afterBagQ, out _);
                if (afterBagQ <= 0)
                {
                    Abort("Không rút được vật phẩm từ rương vào hành trang", true);
                    return;
                }
            }
            SetSub(GomTradeSubState.NavMeetMap, "Ra điểm hẹn M" + _active.MeetMapId);
        }

        private int PickNextChestSlot(Item[] arr, IList<int> targetIds)
        {
            while (true)
            {
                int slot = GomInventory.FindFirstMatchedSlot(arr, targetIds, _chestSkipSlots);
                if (slot < 0) return -1;
                if (slot == _chestLastSlot)
                {
                    _chestSlotTries++;
                    if (_chestSlotTries >= 2)
                    {
                        _chestSkipSlots.Add(slot);
                        _chestLastSlot = -1;
                        _chestSlotTries = 0;
                        continue;
                    }
                }
                else
                {
                    _chestLastSlot = slot;
                    _chestSlotTries = 1;
                }
                return slot;
            }
        }

        private void TickNavMeetMap(long now)
        {
            if (TileMap.mapID == _active.MeetMapId)
            {
                if (MapRouter.Instance.IsBusy) MapRouter.Instance.Cancel();
                if (Char.isLoadingMap || Char.ischangingMap)
                {
                    _status = "Đang tải điểm hẹn M" + _active.MeetMapId + "...";
                    return;
                }
                _arrivedMeetAt = now;
                _groundedAt = 0;
                _groundMoveFlushed = false;
                _zoneLockedSent = false;
                _zoneTries = 0;
                _pendingPickZone = -1;
                _queuedPickZone = -1;
                SetSub(GomTradeSubState.FindOrJoinZone, "Vào khu hẹn M" + _active.MeetMapId);
                return;
            }
            if (!MapRouter.Instance.IsBusy) MapRouter.Instance.GoTo(_active.MeetMapId);
            _status = "Bay tới điểm hẹn M" + _active.MeetMapId;
        }

        private void TickRefreshHome(long now)
        {
            int home = 21 + (GameOps.Me != null ? System.Math.Clamp(GameOps.Me.cgender, 0, 2) : 0);
            if (TileMap.mapID != home)
            {
                _arrivedHomeAt = 0;
                if (MapRouter.Instance.IsBusy && MapRouter.Instance.TargetMapId != home) MapRouter.Instance.Cancel();
                if (!MapRouter.Instance.IsBusy) MapRouter.Instance.GoTo(home);
                _status = "Lời mời chưa mở GD — về nhà làm mới đường đi";
                return;
            }
            if (MapRouter.Instance.IsBusy) MapRouter.Instance.Cancel();
            if (!EnsureGrounded(now)) { _status = "Chờ ổn định tại nhà..."; return; }
            if (_arrivedHomeAt == 0) _arrivedHomeAt = now;
            if (now - _arrivedHomeAt < 1200L) { _status = "Đã về nhà — chuẩn bị quay lại điểm hẹn"; return; }
            SetSub(GomTradeSubState.NavMeetMap, "Quay lại điểm hẹn M" + _active.MeetMapId);
        }

        private void BeginRefreshHome()
        {
            _arrivedHomeAt = 0;
            _firstInviteAt = _lastInviteAt = 0;
            _inviteAttempts = 0;
            _partnerSeenAt = 0;
            _sentInvited = false;
            _active.PartnerCharId = 0;
            SetSub(GomTradeSubState.RefreshHome, "Lời mời chưa mở GD — về nhà rồi quay lại điểm hẹn");
        }

        private void TickFindOrJoinZone(long now)
        {
            if (TileMap.mapID != _active.MeetMapId) { _groundedAt = 0; SetSub(GomTradeSubState.NavMeetMap, "Quay lại điểm hẹn"); return; }
            if (Char.isLoadingMap || Char.ischangingMap) { _groundedAt = 0; return; }
            if (_active.MeetZoneId >= 0 && TileMap.zoneID == _active.MeetZoneId)
            {
                _partnerSeenAt = 0;
                SetSub(GomTradeSubState.ApproachPartner, "Đợi " + (_active.ResolvePartnerByName ? _active.PartnerCharName : "#" + _active.PartnerCharId) + " K" + TileMap.zoneID);
                return;
            }
            // Bắt buộc hạ cánh vững & đợi ổn định map sau khi vừa Capsule tới (tránh chuyển khu quá nhanh gây lag map không hiện người)
            if (!EnsureGrounded(now))
            {
                _groundedAt = 0;
                _groundMoveFlushed = false;
                _status = "Chờ hạ cánh ổn định M" + TileMap.mapID + "...";
                return;
            }
            if (_groundedAt == 0 || (_mapEnteredAt > 0 && _groundedAt < _mapEnteredAt)) _groundedAt = now;
            if (!_groundMoveFlushed)
            {
                _groundMoveFlushed = true;
                try { Service.gI().charMove(); } catch { }
            }
            if (!IsZoneSwitchSettled(now, _mapEnteredAt, _groundedAt))
            {
                _status = "Ổn định map M" + TileMap.mapID + " trước khi đổi khu...";
                return;
            }
            if (_active.MeetZoneId >= 0)
            {
                if (_zoneTries >= 5 && now - _zoneSwAt >= ZoneSwitchRetryMs)
                {
                    if (_active.FixedZone) { Abort("Không vào được khu " + _active.MeetZoneId, true); return; }
                    _bridge.SendMeetZoneFailed(_active.SessionId, _active.MeetMapId, _active.MeetZoneId, "Không vào được K" + _active.MeetZoneId);
                    _active.MeetZoneId = -1;
                    _zoneTries = 0;
                    _pendingPickZone = -1;
                    _queuedPickZone = -1;
                    return;
                }
                if (now - _zoneSwAt >= ZoneSwitchRetryMs) { _zoneSwAt = now; _zoneTries++; Service.gI().requestChangeZone(_active.MeetZoneId, -1); }
                _status = "Vào khu hẹn K" + _active.MeetZoneId + " (thử " + _zoneTries + "/5)";
                return;
            }
            if (!_active.IsZonePicker && now - _arrivedMeetAt < 4500L) { _status = "Chờ Acc Nhận chốt khu..."; return; }
            int others = GameScr.vCharInMap != null ? GameScr.vCharInMap.size() : 0;
            if (TileMap.zoneID >= 2 && (others <= 6 || (_pendingPickZone == TileMap.zoneID && others < 12)))
            {
                LockCurrentMeetZone();
                return;
            }
            if (_queuedPickZone >= 0)
            {
                int bz = _queuedPickZone;
                _queuedPickZone = -1;
                if (bz != TileMap.zoneID)
                {
                    if (now - _zoneSwAt >= ZoneSwitchRetryMs)
                    {
                        _pendingPickZone = bz;
                        _zoneSwAt = now;
                        Service.gI().requestChangeZone(bz, -1);
                    }
                    return;
                }
                LockCurrentMeetZone();
                return;
            }
            if (now - _zoneAskAt >= ZoneListAskMs)
            {
                _zoneAskAt = now;
                _waitingZoneList = true;
                Service.gI().openUIZone();
            }
            _status = "Tìm khu vắng điểm hẹn...";
        }

        private void LockCurrentMeetZone()
        {
            _active.MeetZoneId = TileMap.zoneID;
            if (!_zoneLockedSent)
            {
                _zoneLockedSent = true;
                int pl = GameScr.vCharInMap != null ? GameScr.vCharInMap.size() + 1 : 1;
                _bridge.SendMeetZoneLocked(_active.SessionId, TileMap.mapID, TileMap.zoneID, pl, 15);
            }
            _partnerSeenAt = 0;
            SetSub(GomTradeSubState.ApproachPartner, "Chốt khu K" + TileMap.zoneID);
        }

        private void TickApproachPartner(long now)
        {
            if (TileMap.mapID != _active.MeetMapId) { SetSub(GomTradeSubState.NavMeetMap, "Quay lại điểm hẹn"); return; }
            if (_active.MeetZoneId >= 0 && TileMap.zoneID != _active.MeetZoneId) { SetSub(GomTradeSubState.FindOrJoinZone, "Vào K" + _active.MeetZoneId); return; }
            if (_active.ResolvePartnerByName && _active.FixedZone && _active.IsGiver &&
                !Char.isLoadingMap && !Char.ischangingMap &&
                !IsTradePanelOpen() && ShouldRefreshMeetRoute(now, _subEnteredAt, _firstInviteAt, _inviteAttempts))
            {
                BeginRefreshHome();
                return;
            }
            if (!EnsureGrounded(now)) { _status = "Hạ cánh K" + TileMap.zoneID + "..."; return; }

            Char me = GameOps.Me;
            // Acc Nhận: giữ vững mặt đất cách xa mép cổng (không chạy đuổi theo Acc Chuyển)
            if (!_active.IsGiver)
            {
                if (me != null && TileMap.pxw > 240 && (me.cx < 84 || me.cx > TileMap.pxw - 84))
                {
                    if (now - _lastTeleAt >= 200L)
                    {
                        _lastTeleAt = now;
                        int safeX = System.Math.Clamp(me.cx, 120, TileMap.pxw - 120);
                        int safeY = GameOps.FindFloorY(safeX, System.Math.Max(24, me.cy));
                        GameOps.TeleportTo(safeX, safeY, snapFloor: false, maxHopPx: 96);
                    }
                    _status = "Chỉnh vị trí đứng kho K" + TileMap.zoneID;
                    return;
                }
                Char pRecv = GameScr.findCharInMap(_active.PartnerCharId);
                if (pRecv != null && !_sentArrived) { _sentArrived = true; _bridge.SendTradeProgress(_active.SessionId, "arrived", 0, null, 0, 0, 0, 0, 0, 0, 0, ""); }
                _status = pRecv != null
                    ? ("Chờ #" + _active.PartnerCharId + " mời GD (K" + TileMap.zoneID + ")")
                    : ("Đợi #" + _active.PartnerCharId + " K" + TileMap.zoneID);
                return;
            }

            // Chế độ một tài khoản: tìm đúng tên trong khu hiện tại rồi khóa CharID thật trước khi mời.
            if (_active.ResolvePartnerByName)
            {
                Char named = FindUniqueNamedPartner(_active.PartnerCharName, me?.charID ?? 0);
                if (named == null)
                {
                    _active.PartnerCharId = 0;
                    _partnerSeenAt = 0;
                    _status = "Đợi " + _active.PartnerCharName + " K" + TileMap.zoneID;
                    return;
                }
                _active.PartnerCharId = named.charID;
            }
            // Mọi thao tác giao dịch sau đó dùng CharID đã xác minh trên map.
            Char partner = GameScr.findCharInMap(_active.PartnerCharId);
            if (partner == null)
            {
                if (!_active.FixedZone && !_active.IsZonePicker && _active.MeetZoneId >= 0 && _partnerSeenAt == 0 && now - _subEnteredAt >= GhostZoneTimeoutMs)
                {
                    _bridge.SendMeetZoneFailed(_active.SessionId, _active.MeetMapId, _active.MeetZoneId, "Khu K" + TileMap.zoneID + " lag không thấy #" + _active.PartnerCharId + " — đổi khu khác");
                    _active.MeetZoneId = -1;
                    _zoneTries = 0;
                    _pendingPickZone = -1;
                    _queuedPickZone = -1;
                    SetSub(GomTradeSubState.FindOrJoinZone, "Lag khu -> đổi khu khác");
                    return;
                }
                _partnerSeenAt = 0;
                _status = "Đợi #" + _active.PartnerCharId + " K" + TileMap.zoneID;
                return;
            }
            if (_partnerSeenAt == 0) _partnerSeenAt = now;
            if (!_sentArrived) { _sentArrived = true; _bridge.SendTradeProgress(_active.SessionId, "arrived", 0, null, 0, 0, 0, 0, 0, 0, 0, ""); }

            int partnerFloorY = TileMap.pxh > 48 ? GameOps.FindFloorY(partner.cx, System.Math.Max(24, partner.cy)) : partner.cy;
            var (dstX, dstY, waitLanding) = ComputeApproachTarget(partner.cx, partner.cy, partnerFloorY, partner.isTeleport, now - _partnerSeenAt);
            if (me != null && (System.Math.Abs(me.cx - dstX) > 35 || System.Math.Abs(me.cy - dstY) > 35))
            {
                if (now - _lastTeleAt >= 200L) { _lastTeleAt = now; GameOps.TeleportTo(dstX, dstY, snapFloor: false, maxHopPx: 96); }
                _status = "Áp sát #" + partner.charID;
                return;
            }
            if (waitLanding)
            {
                _status = "Chờ #" + partner.charID + " hạ cánh...";
                return;
            }
            if (me != null && (me.cx != me.cxSend || me.cy != me.cySend))
            {
                try { Service.gI().charMove(); } catch { }
            }
            if (now - _lastInviteAt >= 2500L)
            {
                _lastInviteAt = now;
                if (_firstInviteAt == 0) _firstInviteAt = now;
                _inviteAttempts++;
                Service.gI().giaodich(0, _active.PartnerCharId, -1, -1);
                if (!_sentInvited) { _sentInvited = true; _bridge.SendTradeProgress(_active.SessionId, "invited", 0, null, 0, 0, 0, 0, 0, 0, 0, ""); }
            }
            _status = "Mời GD #" + _active.PartnerCharId;
        }

        private static Char FindUniqueNamedPartner(string name, int ownCharId)
        {
            if (string.IsNullOrWhiteSpace(name) || GameScr.vCharInMap == null) return null;
            Char found = null;
            for (int i = 0; i < GameScr.vCharInMap.size(); i++)
            {
                if (GameScr.vCharInMap.elementAt(i) is not Char candidate || candidate.charID <= 0 || candidate.charID == ownCharId) continue;
                if (!MatchesPartnerName(candidate.cName, name)) continue;
                if (found != null && found.charID != candidate.charID) return null;
                found = candidate;
            }
            return found;
        }

        public static bool MatchesPartnerName(string visibleName, string enteredName)
        {
            if (string.IsNullOrWhiteSpace(visibleName) || string.IsNullOrWhiteSpace(enteredName)) return false;
            string actual = visibleName.Trim();
            string expected = enteredName.Trim();
            if (string.Equals(actual, expected, StringComparison.OrdinalIgnoreCase)) return true;
            if (!actual.StartsWith("[", StringComparison.Ordinal)) return false;
            int end = actual.IndexOf(']');
            if (end < 2 || end > 18) return false;
            return string.Equals(actual.Substring(end + 1).TrimStart(), expected, StringComparison.OrdinalIgnoreCase);
        }
    }
}
