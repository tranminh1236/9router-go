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

## Đợt 1 v0.5.131

| Phần | Phạm vi đã xác minh |
| --- | --- |
| Smart Router | Go có thể chọn `ocg/jev-1.14` qua System One khi combo dùng strategy smart và có connection OpenCode Go. Mock kiểm tra Bearer, wire model ID và kết quả quyết định. |
| Embeddings và usage | P0 giữ hành vi resolve và round trip SQLite. Các ca mock riêng xác nhận embeddings, quota parser và đường persistence Node. |
| RTK và Headroom | Đã có trên hai stack. Ca Headroom Responses #2132 còn mở với cả hai tag Node. |
| Audio và search | Theo dõi Grok TTS/STT, Desearch và Gemini Live STT ở report release. |

[Cấu hình JEV và ma trận release](releases/v0.5.131.md)

## Đợt 2 v0.5.131

- Catalog typed công bố model System One với ID đủ provider. Chromium chọn `ocg/jev-1.14`, lưu cấu hình, reload và xác nhận Smart Router chạy đúng member. Mặc định `oc/jev-1.13-free` vẫn hoạt động.
- Codex ảnh chuyển usage upstream cho client qua JSON, SSE done và binary. Counters SQLite giữ semantics hiện có. [Bằng chứng đợt 2](releases/v0.5.131.md#đợt-2--đóng-phát-hiện-của-reviewer)

## Đợt 3 v0.5.131

- System One trực tiếp ghi đúng một hàng usage có model, provider, connection và client key đã che. SQLite và API Usage cùng trả tổng ở fixture ba gateway. Decision Smart Router giữ hành vi không ghi hàng riêng.
- Native Codex generation dùng model GPT Image và endpoint Images đúng điều kiện. Native edit và Responses tiếp tục dùng chung hợp đồng usage trong JSON, SSE done và binary. [Ma trận và fixture](releases/v0.5.131.md#đợt-3--quota-terminal-usage-system-one-và-native-codex-generation)

## Parity v0.5.131 đợt 4

| Phần | Trạng thái |
| --- | --- |
| OpenCode Go quota | API dashboard trả ba cửa sổ subscription với reset mili giây, phần trăm còn lại và trạng thái xác thực từ fixture Node. Kiểm Chromium và dashboard quota rộng còn mở. |
| OpenDesign | Chat SSE lift alias reasoning, bridge sang Responses giữ reasoning và usage, tuyến Responses native giữ nguyên sự kiện. Go giữ usage upstream khi có trailer riêng. |
| Kiro catalog | API key, External IdP và Builder ID có wire contract riêng khi làm mới catalog. Mock SQLite xác nhận biến thể live, cache và fallback catalog tĩnh. |
| Backlog | Grok TTS/STT, Desearch, Gemini Live STT và Codex native URL-only có phạm vi và fixture gắn với commit nguồn. |

[Xem release matrix và kết quả](releases/v0.5.131.md#đợt-4--provider-và-retry-after-của-lỗi-cuối)

## Parity v0.5.131 đợt 5

- Kiro catalog đọc origin HTTPS từ danh sách vùng registry và từ chối redirect. Các dạng credential được hỗ trợ vẫn nhận catalog live hoặc dùng catalog tĩnh khi refresh lỗi.
- Grok speech và file transcription dùng hai model media typed. Mock xác nhận MP3, base64, timestamps, JSON, text, verbose JSON và thứ tự multipart. Hai tuyến đi qua cap media hiện có.
- Desearch có web search GET, kết quả chuẩn hóa và balance probe cho key mới hoặc đã lưu. Cả hai endpoint cố định và từ chối redirect.

[Xem release matrix và bằng chứng](releases/v0.5.131.md#đợt-5--origin-kiro-grok-audio-và-desearch)

## Parity v0.5.131 đợt 6

- Gemini Live STT dùng PCM16 và `audioStreamEnd`. Model transcribe dùng TEXT, model conversational cũ dùng AUDIO trên cùng protocol.
- Dashboard usage lọc đúng ngày lịch. Quota Codex giữ ba cờ limit và mili giây reset. Fixture UI/API bao gồm Codex và OpenCode Go.
- Codex native trả HTTPS URL và usage trong JSON/SSE với kiểm tra host và credential. URL-only binary còn mở.
- Grok TTS/STT và Desearch dùng cooldown theo phạm vi, chọn account kế tiếp khi phù hợp và giữ pin. Desearch cùng chuẩn NFKC và CR/LF với Node.
- Kiro origin đã được Reviewer xác nhận độc lập. [Release matrix và provenance](releases/v0.5.131.md#đợt-6--gemini-live-dashboard-ảnh-url-và-failover-media)

## Parity v0.5.131 đợt 7

- Picker typed lọc kind trước khi xét ID trùng. Hàng custom giữ capability, alias trỏ chat không chiếm hàng System One. Chromium xác nhận lưu, reload và dispatch custom router cùng với JEV.
- Custom KV capability có hiệu lực ở request đầu, áp dụng các cờ true và thấy thay đổi sau save hoặc xóa. GLM-5.4 công bố vision, video và PDF.
- Fish Audio sử dụng model và voice từ cấu hình cùng request. Audio hoàn chỉnh phục hồi health của connection đã phục vụ theo phạm vi lock.

[Ma trận release và provenance](releases/v0.5.131.md#đợt-7--picker-capabilities-tts-và-hai-lỗi-media)

## Parity v0.5.131 đợt 8

- HuggingFace dùng fal JSON cho T2I và edit, giữ input wrapper và binary cho self-hosted. Go chuẩn hóa ảnh thành `b64_json`.
- Mistral Vibe bổ sung call_source ở credential lane opt-in, giữ metadata do client khai báo và kiểm qua Chat/Responses.
- Watchdog Go kiểm trạng thái daemon bằng Tailscale CLI và JSON. Fixture macOS xác nhận hành vi Go, còn ba ca tiến trình của Node cần Linux.

[Báo cáo và provenance](releases/v0.5.131.md#đợt-8--huggingfacefal-mistral-vibe-watchdog-và-hai-ca-media)

## Parity v0.5.131 đợt 9

- NVIDIA dùng endpoint speech riêng, model từ catalog và ưu tiên voice suffix.
- HuggingFace fal T2I nhận số lượng ảnh nguyên ở ba dạng đã đối chứng.
- Usage giữ đúng nửa đêm server ở UTC và America/Los_Angeles, gồm timestamp Node có mili giây.

[Báo cáo và điều kiện bàn giao](releases/v0.5.131.md#đợt-9--bàn-giao-phạm-vi-v05131)
