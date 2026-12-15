# Ledger nghiệm thu Node

Mỗi lượt bàn giao automation item 8 tra khóa `decolua/9router@<full SHA>` trước khi mở việc. Git tag sau khi peel là nguồn chính. npm `latest` và `gitHead` dùng để đối chiếu. Cập nhật từng cột theo phạm vi. Nghiệm thu ghi kèm cặp SHA và kết quả review/CI.

| Khóa | Lane | Đã thấy | Đã review | Đã nghiệm thu |
| --- | --- | --- | --- | --- |
| `decolua/9router@467e8ed720641e9fb1fbb22545c56036c10078be` | Backend | Node v0.6.2 | Ứng viên Go `aa7efa14074a06684629e40443a7662a4309efaf`, item 106 | Nghiệm thu phạm vi backend cục bộ tại SHA đã review. [#17](https://github.com/tranminh1236/9router-go/pull/17) đã vào main tại `1ebfe877a650c45ad31f79125b6e8e2db6eaca9c`. |
| `decolua/9router@467e8ed720641e9fb1fbb22545c56036c10078be` | UI | Node v0.6.2, delta nền v0.6.1 | HOLD ở `7f150bc027ebd79472f41fd46a6a199933a09915`. Bản sửa [#18](https://github.com/tranminh1236/9router-go/pull/18) chờ review lại. | Chờ Tester/Reviewer và CI trên SHA tích hợp. |

Diễn tập tra lại cùng khóa khi npm vẫn báo 0.6.2 với gitHead là cha tag. Cả hai lane đã có hồ sơ nên giữ các công việc hiện tại. Bằng chứng backend đã review được giữ tại item 106. UI tiếp tục ở #18 với kết quả review mới trước khi ghi nghiệm thu. Các OAuth preview và cấu hình OpenDesign mới cần PM/backend quyết định phạm vi và fixture hợp đồng trước khi có thể nghiệm thu UI.
