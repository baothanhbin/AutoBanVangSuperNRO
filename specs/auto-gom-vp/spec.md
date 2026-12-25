# Spec: MOD X · H TEAM — Auto Gom Vật Phẩm Theo ID (`auto-gom-vp` v1.0.0)
- **Trạng thái:** `da-hoi-tu`
- **Thư mục đích:** `C:\Users\hieun\OneDrive\Desktop\auto-gom-vp`
- **Kiến trúc:** Clean-Room 100% 3 tầng — Go `1.20.14` Web QLTK (`OS=6.1 SUB=6.1`) + Rust IOCP `nro-swarm.exe` (Ẩn tab, Win 7 / Server 2012 R2+ sạch `ProcessPrng`) + `.NET 10` Win32 `NroClient250.exe` (Hiện tab).

## 1. Tài nguyên, Clean-Room & Hợp đồng 3 Tầng (UI ↔ Go QLTK ↔ Client)
- **Cổng TCP riêng không đụng tool khác:** Socket IPC `127.0.0.1:20328`, Web UI `127.0.0.1:20329`, Mutex `Local\ModX_HTeam_AutoGomVP_SingleInstance`.
- **2 vai tài khoản duy nhất:**
  - `receiver` (**Acc Nhận / Kho**): đứng giữ kho, có thể nhập nhiều acc/server; đầy hành trang tự về nhà cất Rương (`getItem(1, slot)`), đầy cả Rương tự chốt `storage_full` xoay sang Acc Nhận kế.
  - `sender` (**Acc Chuyển / Xả đồ**): chạy cuốn chiếu (`MaxTabs`), vừa login đọc ngay `arrItemBag` + `arrItemBox` (`cmd -35`). Không có món khớp ID → chốt `done (0 đồ)` tắt ngay; có đồ trong rương (khi `scan_box=true`) → về nhà rút (`getItem(0, slot)`) → ra điểm hẹn giao; còn dư (do > 8 ô GD hoặc còn đồ trong rương) → xoay tiếp vòng tới khi sạch cả túi lẫn rương.
- **Khóa cứng `CharID` Acc Nhận (Zero-Mistake 3 lớp):**
  1. `StrictCharIDLock` mặc định **BẬT**: **cấm tuyệt đối fallback so tên nhân vật (`PartnerCharName`)** khi `PartnerCharID <= 0`. QLTK chỉ cấp phiên `trade_assign` sau khi Acc Nhận đã online báo `char_id > 0` thật từ server.
  2. Mỗi Acc Nhận có trường tùy chọn `locked_char_id > 0` (người dùng tự ghim cứng từ Web UI): khi Acc Nhận log vào, nếu `liveCharId != locked_char_id` → **khóa phiên ngay**, phát cảnh báo lỗi `CHARID_MISMATCH`, không cho bất kỳ Acc Chuyển nào mời GD.
  3. Phía Client (`.NET 10` & Rust): `ShouldAcceptIncomingTrade(inviterId)` chỉ trả `true` khi `a.PartnerCharId > 0 && inviterId == a.PartnerCharId`; khi mở khung `cmd -86 action=1` đối chiếu lại `partnerId == a.PartnerCharId` (lệch → gửi `giaodich(3)` hủy ngay); khi đối tác khóa (`action=6`) chỉ `giaodich(7)` nếu mọi `tid` đối tác bỏ vào đều nằm trong `target_item_ids`.
- **Hợp đồng dữ liệu 3 tầng:**
  - Settings: `target_item_ids []int`, `scan_box bool` (mặc định `true`), `auto_store_box bool` (mặc định `true`), `strict_char_id_lock bool` (mặc định `true`), `meet_map_id` (`5`=Đảo Kame | `84`=Siêu Thị), `meet_zone_id` (`-1`=tự chọn khu vắng), `trade_timeout_sec` (`100`), `max_tabs` (`20`), `captcha_auto_solve`, `telegram_*`.
  - IPC Client → Go: `hello`, `telemetry` (`char_id`, `char_name`, `bag_matched`, `box_matched`, `bag_free`, `box_free`, `matched_items[]`, `fsm_state`, `status_text`), `inventory_synced` (kèm `bag_items[]`, `box_items[]`, `bag_blocked_full`), `trade_request`, `meet_zone_locked`, `meet_zone_failed`, `trade_progress` (`items[]` từng `(item_id, qty)`), `event`, `captcha_request`.
  - IPC Go → Client: `session_sync`, `config_sync`, `trade_assign` (`session_id`, `role`, `partner_char_id`, `partner_char_name`, `target_item_ids[]`, `max_slots`, `meet_map_id`, `meet_zone_id`, `is_zone_picker`, `pre_action`: `"none"|"withdraw_items"|"store_items"`, `timeout_sec`), `trade_zone_update`, `trade_cancel`, `post_trade_action` (`"done_stop"|"stay_for_next"|"post_store_wait"|"sleep"|"standby"`), `pause`, `resume`, `exit`.

## 2. Đối Chiếu Callee & Ground-Truth Giao Thức NRO v250
| Mục | Nguồn đã xác minh | Ghi chú thực chiến |
|---|---|---|
| Đồng bộ Túi & Rương | `rx.rs:127`, `rx_world.rs:132`, `Controller.cs` `cmd -35/-36` | Server đẩy cả `arrItemBox` ngay lúc login → soi xuyên rương không cần về nhà trước |
| Cất / Rút Rương | `Service.cs` `getItem(type, slot)` = `cmd -40` | `type=1`: Bag → Box; `type=0`: Box → Bag (chỉ chạy ở map nhà `21 + gender`) |
| Giao dịch 1-1 | `Service.cs:178-211`, `Controller.cs:684-720`, `rx.rs:422-460` | `cmd -86`: `0`=mời(`pid`), `1`=nhận(`pid`), `2`=bỏ đồ(`slot,qty`), `3`=hủy, `5`=khóa, `7`=xác nhận; RX `2`=server từ chối ô `indexUI` không GD được; RX `6`=đối tác khóa + list `(tid,qty)` |
| Đồ khóa GD & Trần 8 ô | `Panel.cs:9251-9298`, NRO option `30` | Lọc bỏ mọi ô có `option.id == 30` trước khi bỏ + ghi nhận `rejectedSlots` nếu nhận RX `cmd -86 act=2`; tối đa `min(8, max(1, receiverBagFree))` ô mỗi lượt |
| Bảo mật & Đa tab | `--stdin-launch`, AES-256-GCM vault, Proxy fail-closed | Mật khẩu không lộ trên CLI/log; mỗi tab `Rms` RAM riêng |

## 3. State Machine, `ControlLease` & Lối Thoát Lỗi
- **Tầng `ControlLease`:** `Critical(0)` Relog/Captcha → `Survival(20)` Ăn đậu khi chết/HP thấp → `Navigation(50)` XMap về nhà / ra điểm hẹn → `Task(80)` `GomTradeEngine` → `Idle(100)`.
- **Bảng trạng thái `GomTradeEngine` (C# & Rust đồng nhất):**
  | State | Hành động chính | Điều kiện qua State kế | Timeout & Lối thoát lỗi |
  |---|---|---|---|
  | `Idle` | Chờ `trade_assign`; Sender vừa sync kho gửi `trade_request` nếu `bag+box > 0` | Nhận `trade_assign` → `PrepHome` (nếu có `pre_action`) hoặc `NavMeetMap` | Nếu `bag==0 && box==0` → báo `done_stop`; nếu `bag==0 && box>0 && bag_free==0` → báo `bag_blocked_full` dừng an toàn (không vứt đồ) |
  | `PrepHome` | XMap về nhà `21+gender`; `withdraw_items` gọi `getItem(0,slot)` tới khi sạch rương hoặc đầy túi; `store_items` gọi `getItem(1,slot)` tới khi sạch túi hoặc đầy rương | Hết việc rương → gửi `inventory_synced` → `NavMeetMap` | Timeout phiên (`100s`) / quá 15s không đổi ô → gửi `inventory_synced` và tiến thẳng hoặc `Abort` |
  | `NavMeetMap` | XMap tới `meet_map_id` (`5` Đảo Kame / `84` Siêu Thị) | `map_id == meet_map_id` → `FindOrJoinZone` | Quá hạn `timeout_sec` → `Abort` hủy phiên trả hàng đợi |
  | `FindOrJoinZone` | ZonePicker chọn khu `>=2` vắng nhất → gửi `meet_zone_locked`; bên kia đổi vào `meet_zone_id` | Đúng `meet_zone_id` → `ApproachPartner` | Thử đổi khu 4 lần thất bại → `meet_zone_failed` đổi khu/đổi picker |
  | `ApproachPartner` | Tìm đúng `c.char_id == partner_char_id` (CẤM tìm theo tên), áp sát ≤ 35px; Giver gửi `giaodich(0, partner_char_id)` mỗi 2.5s | RX `cmd -86 act=1` khớp `partner_char_id` → `PutItems` (Giver) / `WaitLockAndVerify` (Receiver) | Lệch `partner_char_id` → `giaodich(3)` hủy ngay; quá hạn `timeout_sec` → `Abort` |
  | `PutItems` | Giver bỏ tối đa `min(8, max_slots)` ô khớp `target_item_ids` (không opt 30, không `rejectedSlots`) cách nhau 350ms | Hết ô hợp lệ → `WaitLockAndVerify` | Đóng khung bất ngờ > 3s / treo > 35s / toàn bộ bị RX `act=2` từ chối → `Abort` |
  | `WaitLockAndVerify` | Gửi `giaodich(5)` khóa; Receiver kiểm mọi `tid ∈ target_item_ids` trong `friend_items` rồi gửi `giaodich(7)` | Cả 2 xác nhận → `WaitComplete` | Sai ID vật phẩm hoặc rỗng → `Abort` gửi `giaodich(3)` ngay |
  | `WaitComplete` | Chờ server đóng phiên (`RX act=7`) | Nhận `act=7` → `VerifyingResult` | Quá 12s chưa đóng → `Abort` |
  | `VerifyingResult` | So tổng số lượng khớp `target_item_ids` trước/sau (min 400/1100ms, max 1400/1800ms) | `delta > 0` → gửi `trade_progress(completed)` + `inventory_synced` → `Idle` | `delta == 0` → `cancelled` trả hàng đợi retry an toàn |

## 4. Tiêu Chí Hội Tụ 3 Tầng
- **T1 (Pure/DST):** `go test -race ./...` (Go TradeHub + Store + Manager + HTTP: khóa cứng CharID, lệch `locked_char_id` chặn GD, xoay vòng túi+rương, đầy túi không rút được, đầy rương xoay Receiver #2, multi-round > 8 ô), `cargo test` (Rust trade/filter/box/charId lock), `NroClient250.exe --selftest` (C# strict CharID, opt-30 filter, multi-ID verify, box scan).
- **T2 (Contract/Callee/Bin):** Build 1-click `build.bat` (Go `1.20.14` kiểm PE `OS=6.1 SUB=6.1`, Rust kiểm `objdump -p` sạch `ProcessPrng`, `.NET 10` single-file publish), `node --check` toàn bộ JS, đối chiếu 100% API/RPC Frontend ↔ Go ↔ Client, `checksize` 0 FAIL, `pack_release.bat` ZIP sạch.
- **T3 (Live):** Chưa test 2 acc live giao dịch thật trên server Teamobi (ghi rõ bước test tay 2 acc khi giao bản build).
