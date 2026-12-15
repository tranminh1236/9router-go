# Ledger nghiệm thu Node

Mỗi lượt bàn giao automation item 8 tra khóa `decolua/9router@<full SHA>` trước khi mở việc. Git tag sau khi peel là nguồn chính. npm `latest` và `gitHead` dùng để đối chiếu. Cập nhật từng cột theo phạm vi. Nghiệm thu ghi kèm cặp SHA và kết quả review/CI.

| Khóa | Lane | Đã thấy | Đã review | Đã nghiệm thu |
| --- | --- | --- | --- | --- |
| `decolua/9router@467e8ed720641e9fb1fbb22545c56036c10078be` | Backend | Node v0.6.2 | Ứng viên Go `aa7efa14074a06684629e40443a7662a4309efaf`, item 106 | Nghiệm thu phạm vi backend cục bộ tại SHA đã review. [#17](https://github.com/tranminh1236/9router-go/pull/17) đã vào main tại `1ebfe877a650c45ad31f79125b6e8e2db6eaca9c`. |
| `decolua/9router@467e8ed720641e9fb1fbb22545c56036c10078be` | UI | Node v0.6.2, delta nền v0.6.1 | HOLD vòng 2 ở `2ae2cf470f84b28eabf6535f95dec9279376d39c` (item 16). Bản sửa [#18](https://github.com/tranminh1236/9router-go/pull/18) chờ review lại. | Chờ Tester/Reviewer và CI trên SHA tích hợp. |

## Diễn tập chỉ đọc ngày 15/12/2026

Replay thủ công `273C3CF5-DE65-4DB4-8444-CECB82510054` lúc 08:34 (Asia/Ho_Chi_Minh), theo [runbook P0](p0-runbook.md#node-v062-và-nghiệm-thu-ui) và bảng khóa trên. Đọc lịch sử automation item 8 bằng `orca automations runs --id 18260db5-ff64-48f5-ba66-8854b70f9a94 --json`. Run 10 `3ba29ecb-9daf-48f7-8da7-aad82e4e495c`, lúc 16:51 ngày 14/12 (Asia/Ho_Chi_Minh), đã hoàn tất và là tham chiếu lịch sử cho lượt replay thủ công này.

`git ls-remote https://github.com/decolua/9router.git 'refs/tags/v0.6.2*'` và `git rev-parse 'v0.6.2^{}'` tại checkout Node sạch trả `467e8ed720641e9fb1fbb22545c56036c10078be`. npm `9router/latest` trả phiên bản `0.6.2`, `gitHead=0518d09cb91816afb82149ea0deecdc464f8203a`, là parent trong metadata commit tag. Tra một khóa `decolua/9router@467e8ed720641e9fb1fbb22545c56036c10078be` được hai quyết định:

- Backend giữ nghiệm thu phạm vi backend trong item 106 và theo dõi #17 đã vào main `1ebfe877a650c45ad31f79125b6e8e2db6eaca9c`.
- UI giữ item 16 và draft #18. Giữ trạng thái chờ CI và QA độc lập trên SHA mới. Các OAuth preview và cấu hình OpenDesign mới cần PM/backend quyết định phạm vi và fixture hợp đồng.

Replay chỉ đọc tag, npm, lịch sử run và hồ sơ hai lane. Lịch 09:00 và CI pin hiện hành giữ nguyên. Khi item 8 bàn giao, dùng mục **Node v0.6.2 và nghiệm thu UI** trong `docs/parity/p0-runbook.md` để tìm ledger này theo cùng khóa. Nếu cả hai lane đã có hồ sơ, ghi kết quả vào item tương ứng đang mở.
