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

## Đợt 1 v0.5.131

- Đã chuyển explicit quota HTTP 413 và 503 sang model/account cooldown theo scope. Lỗi quota trước commit chuyển member và giữ Retry-After. Giữ hành vi request-scoped với HTTP 413 giới hạn kích thước thông thường.
- Đã lọc `uniqueItems` trên dispatch Codex, giữ tên field/definition và literal default/enum. Image usage Go đã vào DB, còn thiếu ở JSON, SSE done và header binary dành cho client.
- Headroom Responses #2132 tái hiện trên cả hai tag Node. Theo dõi riêng cùng các gap OpenDesign chat reasoning và Kiro live catalog. [Bằng chứng và trạng thái từng delta](releases/v0.5.131.md)

## Đợt 2 v0.5.131

- Đã đóng scope quota 413/503, Retry-After terminal JSON/SSE, JSON Schema literals Codex và selector JEV. Quota scope request giữ account có thể chọn. Lỗi sau commit và hủy stream giữ hành vi P0.
- Headroom #2132 trên Go qua byte equality và zero call, còn hai tag Node tái hiện cùng assertion. Usage ảnh Codex đầy đủ theo chế độ. Usage decision Smart Router chưa xuất hiện trong SQLite fixture. [Expected và actual](releases/v0.5.131.md#đợt-2--đóng-phát-hiện-của-reviewer)

## Đợt 3 v0.5.131

- HTTP 413 có mã kích thước rõ ràng giữ phạm vi request dù message nhắc quota. Terminal quota phạm vi request chỉ phát Retry-After của chính lỗi được chọn.
- Usage System One trực tiếp được ghi ở SQLite và tổng hợp ngày. Native Codex generation đã vào endpoint chuẩn. Quota dashboard rộng và phản hồi ảnh native URL-only vẫn còn mở. [Expected và actual](releases/v0.5.131.md#đợt-3--quota-terminal-usage-system-one-và-native-codex-generation)

## Parity v0.5.131 đợt 4

- Terminal error scope account, model và request chỉ mang cửa sổ của chính lỗi được chọn. Ca hai slot của Reviewer qua trên JSON/SSE khi slot khác có 60 giây. Cooldown nội bộ giữ theo TTL của từng slot.
- OpenCode Go hiển thị ba cửa sổ quota. OpenDesign Chat trả trường reasoning canonical mà client cần. Kiro API key bỏ profile cũ khi refresh catalog.
- Codex URL-only vẫn mở trên JSON/SSE/binary. Người dùng có thể tiếp tục dùng các đường base64 đã kiểm chứng. [Bằng chứng và phạm vi backlog](releases/v0.5.131.md#đợt-4--provider-và-retry-after-của-lỗi-cuối)

## Parity v0.5.131 đợt 5

- Đã đóng điều kiện credential origin của Kiro theo review đợt 4. Client riêng cho catalog dùng registry origin ban đầu và giữ static fallback khi upstream trả redirect.
- Desearch che key xuất hiện trong lỗi upstream. Grok STT giữ status khi từ chối transcription và trả message chung cho lỗi native.
- Gemini Live STT, Codex native URL-only và dashboard quota rộng còn mở theo phạm vi fixture. [Chi tiết](releases/v0.5.131.md#đợt-5--origin-kiro-grok-audio-và-desearch)

## Parity v0.5.131 đợt 6

- Usage 7d dùng ngày lịch thay vì số hàng rollup. Fixture thưa đo trước và sau với cùng SQLite trên Node và Go.
- Đã sửa failover HTTP 429 của Grok TTS/STT và Desearch theo scope. Pin không đổi account, cooldown active được bỏ qua khi chọn account và phản hồi terminal giữ Retry-After của chính slot đó.
- Đã sửa Desearch từ chối CR sai. Query qua NFKC, trim và gộp whitespace, với control không được hỗ trợ bị chặn trước upstream.
- URL-only binary và quota dashboard rộng còn mở. [Kết quả](releases/v0.5.131.md#đợt-6--gemini-live-dashboard-ảnh-url-và-failover-media)

## Parity v0.5.131 đợt 7

- Terminal 429 của Grok TTS, Grok STT và Desearch dùng cửa sổ đã tính từ header/body của chính slot được chọn. Fixture 75/91 trả 91, giữ pin và request scope, bỏ header khi slot cuối thiếu cửa sổ.
- TTS đã commit rồi gặp upstream EOF hoặc client write error kết thúc delivery tại chỗ. Usage success giữ 0 hàng và audio đầy đủ ghi một hàng.
- Capability custom đọc được trước khi mở catalog. TTS dọn trạng thái của account đã dùng khi audio hoàn chỉnh, giữ sibling lock và lỗi mới phát sinh.
- Quota dashboard rộng và Codex URL-only binary vẫn còn trong phạm vi cần đo. [Kết quả và backlog](releases/v0.5.131.md#đợt-7--picker-capabilities-tts-và-hai-lỗi-media)

## Parity v0.5.131 đợt 8

- Terminal 429 của Grok TTS/STT và Desearch bỏ header sai cú pháp nếu slot cuối thiếu delay hiệu lực, hoặc thay bằng delay của chính slot đó.
- Grok TTS 200 rỗng giữ wire của từng định dạng. Gateway giữ health và usage cũ khi không giao audio, và không replay sau commit.
- Tuyến HuggingFace qua fal dùng đúng `prompt` và tham số edit. Mistral Vibe chỉ bổ sung `metadata.call_source` cho credential lane đã cấu hình.

[Báo cáo và backlog](releases/v0.5.131.md#đợt-8--huggingfacefal-mistral-vibe-watchdog-và-hai-ca-media)

## Parity v0.5.131 đợt 9

- Go không thử lại POST trên lỗi socket mơ hồ. Đường SendOnce giữ proxy refusal và redirect.
- NVIDIA speech mặc định đến đúng route. HuggingFace fal T2I báo trường n khi count sai hoặc vượt 8.
- Usage today nhận timestamp có mili giây đúng giây đầu của ngày.

[Báo cáo, provenance và việc cần duyệt](releases/v0.5.131.md#đợt-9--bàn-giao-phạm-vi-v05131)
