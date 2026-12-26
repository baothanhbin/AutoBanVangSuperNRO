# Giao dịch vật phẩm tự động

Tool chạy một tài khoản gửi trong client hiện tab. Toàn bộ thông số giao dịch được nhập trên form: ID vật phẩm, số lượng mỗi lượt, map, khu và tên nhân vật người nhận. Gợi ý cho rada 12 là **ID 281, map 0, khu 9**. Người nhận cần ở cùng map và khu để chấp nhận lời mời giao dịch.

Giao diện desktop được viết bằng Rust, không mở trình duyệt. Go backend được nhúng trong `AutoBanVangRada12.exe` và chạy nền để quản lý tài khoản, lịch sử và đồng bộ Sheet; client game vẫn là .NET. Đóng cửa sổ Rust sẽ thoát tool và đóng các tab game do tool quản lý. Ứng dụng không có icon ở khay hệ thống.

Khi số vật phẩm trong túi thấp hơn số lượng mỗi lượt, tool về nhà rút từ rương đến khi túi đầy hoặc rương hết, rồi quay lại điểm giao dịch. Khi cả túi và rương hết vật phẩm có thể giao dịch, tool dừng mời và giữ client mở. Nếu túi đầy vật phẩm khác, tool báo trạng thái để người dùng dọn ô túi.

Nếu đã mời nhiều lần mà khung giao dịch không mở trong 18 giây, hoặc không thấy người nhận ở khu hẹn trong 30 giây, client về nhà rồi quay lại map/khu đã cấu hình để tìm và mời lại. Bước này không mở rương và không can thiệp vào khung giao dịch đã mở.

Danh sách tài khoản hiển thị riêng số rada ID 281 trong túi, trong rương và tổng số theo lần đồng bộ gần nhất, kể cả khi tài khoản đã offline. Dấu `—` nghĩa là chưa có số liệu quét đúng ID 281. Số này không phản ánh thay đổi trên server game sau lần đồng bộ. Lịch sử giao dịch có thể xóa từng dòng hoặc xóa hết.

Ô **Mục tiêu tổng rada ID 281** giới hạn số rada đã giao dịch thành công trên tất cả tài khoản gửi, tính từ lịch sử sau mốc reset. Nhập `0` để không giới hạn. Mỗi lượt mới lấy số nhỏ nhất giữa **Số lượng mỗi lượt** và số còn thiếu đến mục tiêu (ví dụ đã giao 30/35, cấu hình 16 thì lượt tiếp theo tối đa 5); nếu túi vẫn không đủ sau bước lấy từ rương thì giao số đang có. Khi đạt mục tiêu, các tab ngừng tạo lời mời mới nhưng vẫn mở game. Lượt giao dịch đã mở ở nhiều tài khoản có thể hoàn tất và làm tổng vượt mục tiêu. **Reset bộ đếm** đặt lại mốc tính về 0 mà không xóa lịch sử.

Nút **Dừng auto** trên từng tài khoản giữ tab game mở và ngừng tự mời giao dịch; **Tiếp tục auto** bật lại khi chưa đạt mục tiêu. Nút **Đóng tab** tắt client game của tài khoản đó.

Nút **Quét rada tất cả acc** lần lượt đăng nhập các tài khoản gửi đang dừng, đồng bộ rada ID 281 trong túi và rương rồi tự đóng client. Tài khoản đang chạy giao dịch không bị dừng bởi nút quét.

## Đồng bộ Google Sheet

Tool dùng Sheet bạn cấu hình trên máy: tìm tài khoản ở cột B tab `Acc` và ghi tổng rada ID 281 vào cột D; lịch sử giao dịch ghi vào tab `Lịch sử giao dịch`. Khi khởi động, tool tải lịch sử từ Sheet trước khi mở giao diện và bổ sung các giao dịch chỉ có ở máy này.

1. Trong Google Cloud, bật Google Sheets API và tạo service account với khóa JSON.
2. Chia sẻ Sheet cho `client_email` trong JSON với quyền Editor.
3. Chép khóa thành `data/google-service-account.json` trên **mỗi máy** chạy tool.
4. Tạo `data/sheet-config.json` với nội dung `{"spreadsheet_id":"ID_SHEET_CUA_BAN"}`. ID là đoạn nằm giữa `/d/` và `/edit` trong link Sheet. Sao chép file này sang máy khác cùng với khóa JSON rồi mở lại EXE. Thư mục `data` không được đưa lên Git.

Giao diện sẽ báo trạng thái kết nối Sheet. Nếu thiếu khóa, thiếu cấu hình hoặc Google không truy cập được, tool vẫn chạy với lịch sử cục bộ; sau khi cấp quyền và mở lại, tool đồng bộ lại.

## Build và chạy

Trên Windows x64, clone toàn bộ repo rồi chạy `AutoBanVangRada12.exe`; chỉ cần giữ thư mục `game` cạnh file này. Tool tự giải nén Go backend vào `data/runtime` khi mở và dọn file đó khi đóng bình thường. Nhập cấu hình, thêm tài khoản gửi rồi bấm **Chạy**. Tool tự tạo thư mục `data` khi chạy lần đầu; tài khoản và lịch sử trên máy cũ không nằm trong repo.

Chỉ khi sửa source và muốn build lại mới cần cài .NET 10 SDK, Go, Rust toolchain `stable-x86_64-pc-windows-gnu` và MSYS2 MinGW64 GCC. Đóng tool trước khi chạy `build.bat`; script tạo lại client game và một EXE tool chứa cả Rust UI lẫn Go backend.

Chế độ giao dịch này dùng client .NET hiện tab. Bản `ModX_HTeam_AutoGomVP_v103_Public` cũ không tự nhận các thay đổi mã nguồn.
