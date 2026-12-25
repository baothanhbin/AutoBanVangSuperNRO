use std::collections::BTreeMap;

use crate::bot::profile::ItemCountWire;
use crate::state::ItemSlot;

/// NRO option ID 30 = "Không thể giao dịch".
pub const OPT_NON_TRADABLE: i16 = 30;

pub fn is_tradable(slot: &ItemSlot) -> bool {
    !slot.options.iter().any(|o| o.id == OPT_NON_TRADABLE)
}

pub fn is_target_item(tid: i16, targets: &[i16]) -> bool {
    targets.contains(&tid)
}

pub fn count_free_slots(items: &[Option<ItemSlot>]) -> usize {
    items.iter().filter(|s| s.is_none()).count()
}

pub fn count_matched(items: &[Option<ItemSlot>], targets: &[i16]) -> (i32, usize) {
    if targets.is_empty() {
        return (0, 0);
    }
    let mut qty = 0i32;
    let mut slots = 0usize;
    for s in items.iter().flatten() {
        if is_target_item(s.template_id, targets) && is_tradable(s) {
            qty += s.quantity.max(1);
            slots += 1;
        }
    }
    (qty, slots)
}

pub fn snapshot_bag_counts(bag: &[Option<ItemSlot>], targets: &[i16]) -> BTreeMap<i16, i32> {
    let mut map = BTreeMap::new();
    for s in bag.iter().flatten() {
        if is_target_item(s.template_id, targets) && is_tradable(s) {
            *map.entry(s.template_id).or_insert(0) += s.quantity.max(1);
        }
    }
    map
}

pub fn diff_transferred_items(
    before: &BTreeMap<i16, i32>,
    after: &BTreeMap<i16, i32>,
    is_giver: bool,
) -> (i32, Vec<ItemCountWire>) {
    let mut total = 0i32;
    let mut out = Vec::new();
    let mut all_ids = BTreeMap::<i16, ()>::new();
    for &k in before.keys().chain(after.keys()) {
        all_ids.insert(k, ());
    }
    for tid in all_ids.keys().copied() {
        let b = before.get(&tid).copied().unwrap_or(0);
        let a = after.get(&tid).copied().unwrap_or(0);
        let delta = if is_giver { b - a } else { a - b };
        if delta > 0 {
            total += delta;
            out.push(ItemCountWire { item_id: tid, name: String::new(), qty: delta, slots: 0 });
        }
    }
    (total, out)
}

pub fn summarize_matched_named(
    bag: &[Option<ItemSlot>],
    box_items: &[Option<ItemSlot>],
    targets: &[i16],
    scan_box: bool,
    resolve_name: impl Fn(i16) -> String,
) -> Vec<ItemCountWire> {
    let mut list = summarize_matched(bag, box_items, targets, scan_box);
    for it in &mut list {
        it.name = resolve_name(it.item_id);
    }
    list
}

pub fn summarize_matched(
    bag: &[Option<ItemSlot>],
    box_items: &[Option<ItemSlot>],
    targets: &[i16],
    scan_box: bool,
) -> Vec<ItemCountWire> {
    let mut map = BTreeMap::<i16, (i32, usize)>::new();
    for s in bag.iter().flatten() {
        if is_target_item(s.template_id, targets) && is_tradable(s) {
            let e = map.entry(s.template_id).or_insert((0, 0));
            e.0 += s.quantity.max(1);
            e.1 += 1;
        }
    }
    if scan_box {
        for s in box_items.iter().flatten() {
            if is_target_item(s.template_id, targets) && is_tradable(s) {
                let e = map.entry(s.template_id).or_insert((0, 0));
                e.0 += s.quantity.max(1);
                e.1 += 1;
            }
        }
    }
    map.into_iter()
        .map(|(item_id, (qty, slots))| ItemCountWire { item_id, name: String::new(), qty, slots })
        .collect()
}

pub fn find_matched_bag_slots(
    bag: &[Option<ItemSlot>],
    targets: &[i16],
    rejected: &[i8],
    max_slots: usize,
) -> Vec<(usize, i8)> {
    let mut out = Vec::new();
    for (arr_idx, opt) in bag.iter().enumerate() {
        if out.len() >= max_slots {
            break;
        }
        let Some(it) = opt.as_ref() else { continue; };
        if !is_target_item(it.template_id, targets) || !is_tradable(it) {
            continue;
        }
        let ui = arr_idx as i8;
        if rejected.contains(&ui) {
            continue;
        }
        out.push((arr_idx, ui));
    }
    out
}

pub fn find_first_matched_slot(items: &[Option<ItemSlot>], targets: &[i16], skip_slots: &[i8]) -> Option<i8> {
    for (arr_idx, opt) in items.iter().enumerate() {
        let Some(it) = opt.as_ref() else { continue; };
        let slot = arr_idx as i8;
        if skip_slots.contains(&slot) {
            continue;
        }
        if is_target_item(it.template_id, targets) && is_tradable(it) {
            return Some(slot);
        }
    }
    None
}

#[cfg(test)]
mod tests {
    use super::*;
    use crate::state::ItemOption;

    fn mk(tid: i16, qty: i32, idx: i8, locked: bool) -> Option<ItemSlot> {
        Some(ItemSlot {
            template_id: tid,
            quantity: qty,
            index_ui: idx,
            options: if locked { vec![ItemOption { id: OPT_NON_TRADABLE, param: 0 }] } else { vec![] },
        })
    }

    #[test]
    fn filters_option30_and_counts_multi_ids() {
        let bag = vec![
            mk(457, 10, 0, false),
            mk(457, 5, 1, true),  // opt 30 -> excluded
            mk(14, 1, 2, false),
            mk(999, 50, 3, false),
            None,
        ];
        let targets = [457, 14, 15];
        assert_eq!(count_matched(&bag, &targets), (11, 2));
        assert_eq!(count_free_slots(&bag), 1);
        let slots = find_matched_bag_slots(&bag, &targets, &[0], 8);
        assert_eq!(slots, vec![(2, 2)]);
    }

    #[test]
    fn computes_exact_per_id_transfer_deltas() {
        let before = BTreeMap::from([(14, 2), (457, 50)]);
        let after = BTreeMap::from([(14, 0), (457, 20)]);
        let (tot, items) = diff_transferred_items(&before, &after, true);
        assert_eq!(tot, 32);
        assert_eq!(items.len(), 2);
        assert_eq!(items[0].item_id, 14);
        assert_eq!(items[0].qty, 2);
        assert_eq!(items[1].item_id, 457);
        assert_eq!(items[1].qty, 30);
    }
}
