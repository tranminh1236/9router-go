# Hợp đồng tính năng P0

| Phần | Hành vi được kiểm tra |
| --- | --- |
| Chat Completions, Messages, Responses | Model đã resolve, JSON, tool call, schema, SSE, cancellation và lỗi trước hoặc sau khi ghi phản hồi |
| Embeddings | Định danh không resolve trả JSON 400 với `bad_request` theo Node. Endpoint đếm token xử lý local |
| Routing model | Alias và combo đã lưu, ID bare trong catalog được hỗ trợ, node theo prefix hoặc ID, provider/alias đủ điều kiện, và model tùy biến đã đăng ký. Giữ namespace và hậu tố của model khi tuyến đã được chọn rõ ràng |
| Combo | 429 phạm vi model giữ cooldown ở connection/model. Member khác có thể dùng lại account đủ điều kiện của cùng provider. 429 phạm vi request chuyển member ngay. Tín hiệu hết quota account giữ khóa cấp account và bỏ qua account đó ở member tiếp theo |
| Response commitment | Fallback chỉ chạy khi còn có thể thay toàn bộ phản hồi. Sau commit, Chat hoàn tất stream lỗi qua một frame và một `[DONE]` trong fixture đứt kết nối. Messages và Responses giữ terminal event của giao thức tương ứng |
| Quyền quản trị | Phiên hoặc CLI token có quyền quản trị theo Batch 1. Inference key chỉ dùng cho inference và các route tự phục vụ được thiết kế cho key này |
| Node SQLite | Policy allowlist của key, dữ liệu cấu hình và usage có thể đọc trên bản sao Node. Go export/restore policy và rollback từ snapshot Node đã checkpoint |

Cách dùng passthrough đã kiểm tra gồm `provider/model`, `alias/model` và `node-prefix/vendor/model:tag` trên tuyến đã biết. Các namespace client chuyên dụng của Codex và Anthropic Messages giữ quy tắc resolve hiện có. Với một model động chưa có alias, chọn rõ tuyến bằng cú pháp có prefix. Registry/discovery vẫn quản lý việc công bố model và các ràng buộc của connection.

Ollama native nằm ngoài tập client P0. T-007 quan sát riêng hai wire contract bằng mock. [Kết quả đo](delivery-ledger.md)
