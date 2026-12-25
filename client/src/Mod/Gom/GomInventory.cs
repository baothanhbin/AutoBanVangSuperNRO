using System;
using System.Collections.Generic;

namespace Mod.Gom
{
    /// <summary>
    /// Bộ lọc & thống kê vật phẩm đa ID sạch (tự loại trừ option 30 "Không thể giao dịch").
    /// </summary>
    public static class GomInventory
    {
        public const int OptNonTradable = 30;

        public static string DescribeSlots(Item[] arr)
        {
            if (arr == null) return "chưa đồng bộ";
            var items = new List<string>();
            for (int i = 0; i < arr.Length; i++)
            {
                var item = arr[i];
                if (item?.template == null) continue;
                items.Add(item.template.id + "x" + System.Math.Max(1, item.quantity) + (IsTradable(item) ? "" : "(khóa)"));
            }
            return items.Count == 0 ? "trống" : string.Join(",", items);
        }

        public static bool IsTradable(Item item)
        {
            if (item == null || item.template == null) return false;
            if (item.itemOption != null)
            {
                for (int i = 0; i < item.itemOption.Length; i++)
                {
                    var opt = item.itemOption[i];
                    if (opt?.optionTemplate != null && opt.optionTemplate.id == OptNonTradable)
                        return false;
                }
            }
            return true;
        }

        public static bool IsTarget(int templateId, IList<int> targetIds)
        {
            if (targetIds == null || targetIds.Count == 0) return false;
            for (int i = 0; i < targetIds.Count; i++)
                if (targetIds[i] == templateId) return true;
            return false;
        }

        public static int CountFreeSlots(Item[] arr)
        {
            if (arr == null) return 0;
            int free = 0;
            for (int i = 0; i < arr.Length; i++)
                if (arr[i] == null) free++;
            return free;
        }

        public static void CountMatched(Item[] arr, IList<int> targetIds, out int totalQty, out int slotCount)
        {
            totalQty = 0;
            slotCount = 0;
            if (arr == null || targetIds == null || targetIds.Count == 0) return;
            for (int i = 0; i < arr.Length; i++)
            {
                var it = arr[i];
                if (it?.template == null) continue;
                if (!IsTarget(it.template.id, targetIds) || !IsTradable(it)) continue;
                totalQty += System.Math.Max(1, it.quantity);
                slotCount++;
            }
        }

        public static SortedDictionary<int, int> SnapshotBagCounts(Item[] bag, IList<int> targetIds)
        {
            var map = new SortedDictionary<int, int>();
            if (bag == null || targetIds == null || targetIds.Count == 0) return map;
            for (int i = 0; i < bag.Length; i++)
            {
                var it = bag[i];
                if (it?.template == null) continue;
                if (!IsTarget(it.template.id, targetIds) || !IsTradable(it)) continue;
                int id = it.template.id;
                int qty = System.Math.Max(1, it.quantity);
                map[id] = map.TryGetValue(id, out int prev) ? prev + qty : qty;
            }
            return map;
        }

        public static List<MatchedItemStat> DiffTransferred(
            SortedDictionary<int, int> before,
            SortedDictionary<int, int> after,
            bool isGiver,
            out int totalDelta)
        {
            totalDelta = 0;
            var res = new List<MatchedItemStat>();
            var keys = new SortedSet<int>();
            foreach (var k in before.Keys) keys.Add(k);
            foreach (var k in after.Keys) keys.Add(k);
            foreach (int id in keys)
            {
                int b = before.TryGetValue(id, out int bv) ? bv : 0;
                int a = after.TryGetValue(id, out int av) ? av : 0;
                int delta = isGiver ? (b - a) : (a - b);
                if (delta > 0)
                {
                    totalDelta += delta;
                    string name = ResolveTemplateName(id);
                    res.Add(new MatchedItemStat(id, name, delta, 0));
                }
            }
            return res;
        }

        public static List<MatchedItemStat> SummarizeMatched(Item[] bag, Item[] box, IList<int> targetIds, bool scanBox)
        {
            var qtyMap = new SortedDictionary<int, int>();
            var slotMap = new SortedDictionary<int, int>();
            var nameMap = new Dictionary<int, string>();
            Accumulate(bag, targetIds, qtyMap, slotMap, nameMap);
            if (scanBox) Accumulate(box, targetIds, qtyMap, slotMap, nameMap);

            var list = new List<MatchedItemStat>(qtyMap.Count);
            foreach (var kv in qtyMap)
            {
                nameMap.TryGetValue(kv.Key, out string nm);
                slotMap.TryGetValue(kv.Key, out int sl);
                list.Add(new MatchedItemStat(kv.Key, nm ?? ResolveTemplateName(kv.Key), kv.Value, sl));
            }
            return list;
        }

        private static void Accumulate(Item[] arr, IList<int> targetIds, SortedDictionary<int, int> qtyMap, SortedDictionary<int, int> slotMap, Dictionary<int, string> nameMap)
        {
            if (arr == null || targetIds == null || targetIds.Count == 0) return;
            for (int i = 0; i < arr.Length; i++)
            {
                var it = arr[i];
                if (it?.template == null) continue;
                if (!IsTarget(it.template.id, targetIds) || !IsTradable(it)) continue;
                int id = it.template.id;
                qtyMap[id] = (qtyMap.TryGetValue(id, out int q) ? q : 0) + System.Math.Max(1, it.quantity);
                slotMap[id] = (slotMap.TryGetValue(id, out int sl) ? sl : 0) + 1;
                if (!string.IsNullOrEmpty(it.template.name)) nameMap[id] = it.template.name;
            }
        }

        public static void FindMatchedBagSlots(Item[] bag, IList<int> targetIds, HashSet<int> rejectedUi, int maxSlots, List<(int arrIdx, sbyte uiIdx)> dst)
        {
            dst.Clear();
            if (bag == null || targetIds == null || targetIds.Count == 0) return;
            for (int i = 0; i < bag.Length && dst.Count < maxSlots; i++)
            {
                var it = bag[i];
                if (it?.template == null) continue;
                if (!IsTarget(it.template.id, targetIds) || !IsTradable(it)) continue;
                sbyte ui = (sbyte)i;
                if (rejectedUi != null && rejectedUi.Contains(ui)) continue;
                dst.Add((i, ui));
            }
        }

        public static int FindFirstMatchedSlot(Item[] arr, IList<int> targetIds, HashSet<int> skipSlots = null)
        {
            if (arr == null || targetIds == null || targetIds.Count == 0) return -1;
            for (int i = 0; i < arr.Length; i++)
            {
                if (skipSlots != null && skipSlots.Contains(i)) continue;
                var it = arr[i];
                if (it?.template == null) continue;
                if (IsTarget(it.template.id, targetIds) && IsTradable(it))
                    return i;
            }
            return -1;
        }

        public static string ResolveTemplateName(int templateId)
        {
            try
            {
                var tpl = ItemTemplates.get((short)templateId);
                if (tpl != null && !string.IsNullOrEmpty(tpl.name)) return tpl.name;
            }
            catch { }
            return "";
        }
    }
}
