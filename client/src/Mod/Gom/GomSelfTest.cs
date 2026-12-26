using System;
using System.Collections.Generic;
using ModKit;

namespace Mod.Gom
{
    public static class GomSelfTest
    {
        public static void Register()
        {
            ModSelfTest.ExtraPluginTests += check =>
            {
                // 1. Strict CharID lock (rejects 0 and mismatch, zero name fallback)
                var eng = new GomTradeEngine(new GomBridge());
                eng.Assign(new GomTradeAssignment { SessionId = "s0", PartnerCharId = 0, PartnerCharName = "OnlyName" });
                check("Gom.StrictCharIdLock rejects PartnerCharId==0", !eng.IsActive);

                eng.Assign(new GomTradeAssignment { SessionId = "s1", PartnerCharId = 888999, PartnerCharName = "Kho", TargetItemIds = new List<int> { 457 } });
                check("Gom.StrictCharIdLock accepts exact & rejects mismatch",
                    eng.IsActive && eng.ShouldAcceptIncomingTrade(888999) && !eng.ShouldAcceptIncomingTrade(888998) && !eng.ShouldAcceptIncomingTrade(0));

                var named = new GomTradeEngine(new GomBridge());
                named.Assign(new GomTradeAssignment { SessionId = "named", Role = "giver", PartnerCharName = "NguoiNhan", FixedZone = true, ResolvePartnerByName = true, TargetItemIds = new List<int> { 281 } });
                check("Gom.Name target waits for a live CharID before accepting trade", named.IsActive && !named.ShouldAcceptIncomingTrade(999));
                check("Gom.Name target ignores clan prefix only", GomTradeEngine.MatchesPartnerName("[36b] NguoiNhan", "NguoiNhan") && !GomTradeEngine.MatchesPartnerName("OtherNguoiNhan", "NguoiNhan"));
                check("Gom.Goal caps final trade without exceeding configured quantity",
                    GomEngine.EffectiveTradeQty(16, 5) == 5 &&
                    GomEngine.EffectiveTradeQty(16, 20) == 16 &&
                    GomEngine.EffectiveTradeQty(16, 0) == 0);
                check("Gom.Trade offers one item from a stack when one remains",
                    GomTradeEngine.WireQtyForOffer(1, 1) == 0 &&
                    GomTradeEngine.WireQtyForOffer(10, 1) == 1);
                check("Gom.Invite refreshes route only after unanswered invites or missing partner",
                    !GomTradeEngine.ShouldRefreshMeetRoute(17000, 1000, 2000, 4) &&
                    !GomTradeEngine.ShouldRefreshMeetRoute(21000, 1000, 2000, 2) &&
                    GomTradeEngine.ShouldRefreshMeetRoute(21000, 1000, 2000, 4) &&
                    !GomTradeEngine.ShouldRefreshMeetRoute(30000, 1000, 0, 0) &&
                    GomTradeEngine.ShouldRefreshMeetRoute(31000, 1000, 0, 0));

				var paused = new GomEngine(new GomBridge());
				paused.Trade.Assign(new GomTradeAssignment { SessionId = "pause", Role = "giver", PartnerCharName = "NguoiNhan", FixedZone = true, ResolvePartnerByName = true });
				paused.SetAutoEnabled(false);
				bool keptTrade = paused.Trade.IsActive && !paused.AutoEnabled;
				paused.SetAutoEnabled(true);
				check("Gom.AutoPause keeps game and pending trade alive", keptTrade && paused.Trade.IsActive && paused.AutoEnabled);

                // 2. Inventory filter option 30 & multi-ID slots & rejected slot skip
                Item Mk(short tid, int qty, int idx, bool locked)
                {
                    var it = new Item { template = new ItemTemplate(tid, 0, 0, "T" + tid, "", 0, 0, 0, 0, false), quantity = qty, indexUI = idx };
                    if (locked) it.itemOption = new[] { new ItemOption { optionTemplate = new ItemOptionTemplate { id = GomInventory.OptNonTradable } } };
                    return it;
                }
                var bag = new Item[] { Mk(457, 25, 0, false), Mk(457, 5, 1, true), Mk(14, 1, 2, false), Mk(999, 10, 3, false), null };
                var targets = new List<int> { 457, 14, 15 };
                GomInventory.CountMatched(bag, targets, out int q, out int sl);
                var dst = new List<(int, sbyte)>();
                GomInventory.FindMatchedBagSlots(bag, targets, new HashSet<int> { 0 }, 8, dst);
                check("Gom.Inventory filters option30 + multi-ID + rejected slot",
                    q == 26 && sl == 2 && GomInventory.CountFreeSlots(bag) == 1 && dst.Count == 1 && dst[0].Item2 == 2);

                var sixteenRada = new Item[20];
                for (int i = 0; i < 16; i++) sixteenRada[i] = Mk(281, 1, i, false);
                GomInventory.FindMatchedBagSlots(sixteenRada, new List<int> { 281 }, null, GomRuntimeConfig.MaxTradeSlots, dst);
                check("Gom.Inventory selects 16 non-stackable Rada for one trade", dst.Count == 16 && dst[15].Item2 == 15);

                // 3. Multi-ID offer verification
                bool okValid = GomTradeEngine.VerifyOfferMultiPure(targets, new[] { (457, 10), (14, 1) }, out int tot, out _) && tot == 11;
                bool rejBad = !GomTradeEngine.VerifyOfferMultiPure(targets, new[] { (457, 10), (777, 1) }, out _, out _);
                bool rejEmpty = !GomTradeEngine.VerifyOfferMultiPure(targets, Array.Empty<(int, int)>(), out _, out _);
                check("Gom.VerifyOfferMulti enforces target whitelist", okValid && rejBad && rejEmpty);

                // 4. Exact per-ID transfer delta
                var before = new SortedDictionary<int, int> { [14] = 3, [457] = 100 };
                var after = new SortedDictionary<int, int> { [14] = 1, [457] = 60 };
                var diff = GomInventory.DiffTransferred(before, after, true, out int delta);
                check("Gom.DiffTransferred computes exact per-ID deltas", delta == 42 && diff.Count == 2);

                // 5. Stale action=7 before trade panel opens MUST NOT jump to VerifyingResult
                var eng2 = new GomTradeEngine(new GomBridge());
                eng2.Assign(new GomTradeAssignment { SessionId = "s2", PartnerCharId = 777001, TargetItemIds = new List<int> { 457 } });
                eng2.OnTradeEvent(7, 0, 0);
                check("Gom.TradeEngine ignores stale action=7 before panel opens", eng2.SubState == GomTradeSubState.NavMeetMap);

                // 6. GomEngine.AssignTrade MUST cancel pending _doneStopAt timer (prevents window self-exit inside 700ms window)
                var gomEng = new GomEngine(new GomBridge());
                gomEng.HandlePostTradeAction("sleep");
                bool armed = gomEng.HasPendingDoneStop;
                gomEng.AssignTrade(new GomTradeAssignment { SessionId = "s3", PartnerCharId = 888001, TargetItemIds = new List<int> { 457 } });
                check("Gom.Engine.AssignTrade resets pending _doneStopAt", armed && !gomEng.HasPendingDoneStop && gomEng.Trade.IsActive);

                // 7. Regression: arrItemBox items with default indexUI==0 MUST return true array index (not 0) + support skipSlots
                var boxWithZeroUi = new Item[] { Mk(12, 1, 0, false), null, Mk(457, 10, 0, false), Mk(457, 20, 0, false) };
                int firstSlot = GomInventory.FindFirstMatchedSlot(boxWithZeroUi, targets);
                int skippedSlot = GomInventory.FindFirstMatchedSlot(boxWithZeroUi, targets, new HashSet<int> { 2 });
                check("Gom.Inventory.FindFirstMatchedSlot uses true array index & skipSlots", firstSlot == 2 && skippedSlot == 3);

                // 8. Regression: ComputeApproachTarget waits for sky landing <4s then converges directly on hovering partner (no 100s deadlock)
                var apWait = GomTradeEngine.ComputeApproachTarget(300, 5, 336, false, 1500);
                var apHoverDone = GomTradeEngine.ComputeApproachTarget(300, 120, 336, false, 4500);
                var apGround = GomTradeEngine.ComputeApproachTarget(300, 330, 336, false, 100);
                check("Gom.ApproachTarget handles sky landing and hover fallback without deadlock",
                    apWait.dstY == 336 && apWait.waitLanding && apHoverDone.dstY == 120 && !apHoverDone.waitLanding && apGround.dstY == 336 && !apGround.waitLanding);

                // 9. Regression: post-capsule zone switch waits until grounded + >=2400ms after map entry & >=1200ms after landing
                bool blockUngrounded = !GomTradeEngine.IsZoneSwitchSettled(8000, 5000, 0);
                bool blockTooSoon = !GomTradeEngine.IsZoneSwitchSettled(6500, 5000, 5800);
                bool blockPostGround = !GomTradeEngine.IsZoneSwitchSettled(7450, 5000, 6500);
                bool allowSettled = GomTradeEngine.IsZoneSwitchSettled(7800, 5000, 6500);
                bool allowAlreadyInMap = GomTradeEngine.IsZoneSwitchSettled(20000, 5000, 19900);
                check("Gom.ZoneSwitchSettle delays post-capsule zone change cleanly",
                    blockUngrounded && blockTooSoon && blockPostGround && allowSettled && allowAlreadyInMap);
            };
        }
    }
}
