# Lỗi đã xử lý và backlog P0

## Bốn assertion từ Batch 1

| Assertion | Quy tắc ứng viên Go | Nguồn Node v0.5.128 và fixture |
| --- | --- | --- |
| T-001, unknown model trả 4xx | Provider chưa đăng ký, bare ID không resolve hoặc alias trỏ tuyến chưa đăng ký trả lỗi cục bộ. Chat, Messages và Responses trả 404 `invalid_request_error/model_not_found`. Embeddings trả 400 `invalid_request_error/bad_request`. T-001 kiểm tra cả thông điệp và log upstream rỗng | `open-sse/services/model.js` (parse, alias, inference), `src/sse/services/model.js` (node prefix), `src/sse/handlers/chat.js` và `embeddings.js` (credential miss), `open-sse/config/errorConfig.js` (type/code) |
| T-004b, combo trả nội dung từ member thứ hai | Hai account cố định nhận 429 `mock overloaded`, sau đó một account đủ điều kiện phục vụ model `echo` | `open-sse/config/errorConfig.js` khớp `overloaded` với backoff. `src/sse/services/auth.js` ghi `modelLock_…`. Mock trả 429 với Retry-After và mã chung `rate_limit_exceeded` |
| T-004b, cuộc gọi cuối là `echo` | Danh sách đã thử theo member tách khỏi danh sách account đã bị loại khỏi combo. Model lock không loại account khỏi các member khác | `src/sse/services/auth.js` kiểm tra lock với model hiện tại, `open-sse/services/combo.js` chuyển member khi verdict cho phép |
| T-004d, stream combo trả đúng nội dung | Cùng fallback 429 trước commit. Chỉ member thành công phát nội dung và một `[DONE]` | T-004d tái dùng fixture T-004b ở chế độ SSE và T-004 giữ điều kiện sau commit |

## Khác biệt đã ghi nhận

- T-004g và T-004h dùng kỳ vọng theo từng stack. Go tin tín hiệu account rõ ràng và giữ khóa account. Khi 429 chỉ là throttling chung, Go giữ hành vi bảo thủ account cooldown, trừ classifier riêng của provider đã biết phạm vi. Node trong các fixture dùng model lock mặc định, với các ngoại lệ theo provider trong nguồn như hạn ngạch premium GitHub. Khi 429 chỉ đích danh request, Go thử member tiếp theo ngay. Node thử hai account của model đó trước. Header Retry-After đi qua nhánh quota terminal trên Go và cung cấp thời gian model/account cooldown.
- Node suy ra OpenAI cho bare ID lạ kể cả khi có credential OpenAI hoạt động. Go yêu cầu bare ID có route đã biết và trả lỗi tại chỗ. Test Go `TestUnresolvedModelsStayLocalWithConfiguredOpenAI` ghim biến thể có sẵn credential loopback.
- T-004e còn khác mã lỗi trên model đã hết lượt. Node trả 503, Go trả 429 cho lần đầu và 502 khi cả hai lock còn hiệu lực trong lần gọi lại. Hai bên đều chỉ gọi upstream hai lần. Chuẩn hóa mã lỗi khi tất cả account đang cooldown là backlog riêng.
- Các hàng quan sát khác gồm auth trên `/v1/models`, route root so với `/api/v1`, usage chunk SSE, và số `[DONE]` khi fallback qua giao thức khác. Giữ các giá trị đo ở ma trận để Reviewer quyết định theo client mục tiêu.
- T-007 xác nhận sai khác Ollama native với mock. Node gọi upstream /api/chat và chuyển usage 2+1 sang OpenAI SSE. Go gọi /v1/chat/completions. Ở client route /v1/api/chat, Node trả NDJSON với hai done:true, Go trả SSE với một [DONE]. /api/v1/api/chat trả 200 trên Node và 404 trên Go. Mở rộng native khi client mục tiêu yêu cầu.
- PostgreSQL, trình duyệt thật và provider thật cần evidence riêng. Các gate nằm trong [checklist smoke](cases.md).
