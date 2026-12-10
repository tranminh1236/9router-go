# Ca kiểm tra P0

Mỗi cặp Node/Go khởi động mock và gateway mới, dùng bản sao fixture SQLite riêng. Fixture chứa hai account OpenAI-compatible và một account Messages-compatible, hai client key giả lập, combo, alias và vài hàng usage. T-006 dùng các thư mục riêng cho từng lần khởi động.

| Ca | Kiểm chứng |
| --- | --- |
| T-001 | Models list, Chat, Messages, Responses, local count tokens. Ba nhóm ID không resolve trên bốn endpoint, số gọi upstream bằng 0, alias và passthrough đã cấu hình vẫn chạy |
| T-002 | JSON, SSE, tool arguments rỗng và schema |
| T-003 | SSE thành công, mất kết nối, cancellation và upstream HTML |
| T-004, T-004f | Sau commit giữ một lần gọi và một terminal theo hợp đồng. Trước commit khi 503 fallback qua provider khác |
| T-004b, T-004d | Cùng provider chuyển member sau 429 model-scoped ở JSON và SSE |
| T-004c | Fallback qua provider khác |
| T-004e | Hết các account của một model và cooldown chặn việc gọi lại |
| T-004g | 429 request-scoped và throttle thiếu chỉ dấu phạm vi |
| T-004h | 429 quota account, chỉ hai account fixture, sibling, cooldown và Retry-After |
| T-005 | Hai key fixture, allowlist, phiên và quyền quản trị sau fix. Probe ghi quản trị dùng payload sai định dạng và chỉ kiểm tra từ chối trước validation |
| T-006 | Node ghi snapshot, Go đọc/export, restore vào thư mục mới, kiểm tra policy, schema và rollback bằng snapshot Node |
| T-007 | Quan sát native Ollama và OpenAI-compatible bằng mock, ngoài tập client P0. Ghi status, Content-Type, tuyến upstream, terminal và usage theo từng stack |

## Checklist smoke còn mở

- [ ] T-001 và T-002 với OpenAI SDK/Responses client và client Messages thực tế. Kiểm tra đường dẫn, model alias, tool call, JSON schema và usage chunks.
- [ ] T-003, T-004, T-004d và T-004f với client streaming thật. Kiểm tra cancellation và cách client đọc terminal event.
- [ ] T-007 chỉ mở rộng native Ollama khi owner xác nhận tên/version client và tuyến native sẽ dùng. Chốt model tag, NDJSON terminal đúng một lần, usage, cancellation và mất upstream.
- [ ] T-004b, T-004e, T-004g và T-004h với account test của provider sẽ vận hành. Kiểm tra tín hiệu scope thực tế, Retry-After/cooldown và việc giữ connection filter khi chuyển member.
- [ ] T-005 với dashboard qua trình duyệt, phiên, CLI token và key inference riêng cho môi trường canary.
- [ ] T-006 qua rollout canary và rollback với snapshot dành riêng cho canary. PostgreSQL cần bài kiểm tra riêng nếu chọn làm đích.

## Ca đợt 1 v0.5.131

| Ca | Kiểm chứng |
| --- | --- |
| Quota wording và stream | `TestRelease05131ComboQuotaWording` và `TestRelease05131QuotaScopeAndRetryAfter`. HTTP 413 code-only, TPM, 503 quota, 413 kích thước, Retry-After và account rõ scope. Giữ nguyên P0 T-003/T-004 cho lỗi sau commit. |
| Codex tool schema | `TestForwardCodex_Release05131ToolSchema`. Chat, namespace Responses và đối chứng dùng chung executor. Chạy fixture mới trên cả hai tag Node. |
| Smart JEV | `TestRelease05131SmartJev` và Node `opencode-go-systemone.test.js`. Catalog kind, forwarding đúng model, auth, cấu trúc câu hỏi và lựa chọn. |
| Adjacent | Embeddings, usage/quota, RTK và Headroom mock. Usage ảnh Codex phía client và parity Headroom #2132 phía Go còn mở. |

[Kết quả từng stack và provenance](releases/v0.5.131.md)

## Ca Reviewer ở đợt 2

| Ca | Kỳ vọng và kết quả |
| --- | --- |
| Wrapped quota | 413/503 với request/model/account có số hit, khóa SQLite và Retry-After đúng. 413 kích thước không park. |
| Schema literals | Codex chỉ duyệt vị trí JSON Schema. Giữ map key, const, examples và literal. |
| JEV picker | Chromium qua catalog typed, chọn, lưu, reload, dispatch và default. |
| Codex ảnh | Qua 18 ca native/Responses theo JSON/SSE/binary, giữ ảnh thiếu usage, total header có điều kiện và một hàng usage. Ca lỗi stream không tạo usage. |
| Headroom | Go byte equality và zero call với #2132. Native tool-output hợp lệ vẫn nén và giữ call IDs. |

[Kết quả P0, Go/Race và Node](releases/v0.5.131.md#đợt-2--đóng-phát-hiện-của-reviewer)

## Ca đợt 3 v0.5.131

| Ca | Kỳ vọng và bằng chứng |
| --- | --- |
| 413 kích thước | Reviewer code payload_too_large cộng wording quota. Member khỏe trả một terminal, hai khóa SQLite vẫn trống. |
| Terminal Retry-After | 413/429/503, JSON và SSE, có hoặc thiếu cửa sổ của terminal. Giữ policy chọn lỗi đầu và TTL account/model. |
| System One direct và decision | Fixture Node cũ, Node mới, Go cùng direct 23/4 và chat 2/1. API tổng hợp ra hai request, 25/5. Probe, thiếu hoặc lỗi usage không ghi hàng. |
| Codex native generation | Chọn đúng endpoint/model/payload. Ma trận 30 ca gồm JSON/SSE/binary cho native generation/edit và Responses. Đối chứng multipart reference, controls ngoài scope, fallback, malformed và no-image. |

[Bằng chứng và SHA](releases/v0.5.131.md#đợt-3--quota-terminal-usage-system-one-và-native-codex-generation)

## Parity v0.5.131 đợt 4

| Ca | Expected / actual |
| --- | --- |
| `TestOpenCodeGoQuotaDashboard` | 9 fixture chung. Go và hai tag trả cùng windows, reset mili giây, clamp và status/message. |
| `TestOpenDesignReasoningLanes` | Go qua Chat alias, Chat-to-Responses và native Responses. Node cũ thiếu alias lift, Node mới qua. Chat trailer-only có khác biệt usage được ghi trong release matrix. |
| `TestHandleModels_KiroCatalogCredentials` | API key không gửi profile cũ, IdP có header và ARN, Builder ID chỉ có ARN. Mock Go xác nhận 403 fallback và cache; Node cũ là đối chứng thiếu TokenType. |
| `TestReview3TerminalAccountQuotaDoesNotBorrowWindow` | Hai slot, account và model, JSON/SSE. Terminal giữ 17 giây của mình hoặc không có reset. Ca request/size cũ và ca synthetic exhaustion qua riêng. |

[Fixture và provenance](releases/v0.5.131.md#đợt-4--provider-và-retry-after-của-lỗi-cuối)

## Parity v0.5.131 đợt 5

| Ca | Expected / actual |
| --- | --- |
| `TestKiroCatalogCredentialOrigin` | Hai vùng hỗ trợ chọn đúng origin HTTPS, vùng lạ dùng vùng mặc định, connection base URL bỏ qua. |
| `TestHandleModels_KiroCatalogCredentials` | Success giữ catalog live. Redirect cùng origin hoặc khác scheme, host, port dừng sau một request và quay về catalog tĩnh. |
| `TestXAIAudioRoutes` | TTS MP3/base64/timestamps, STT multipart file cuối và JSON/text/verbose JSON. Sai định dạng dừng trước dispatch, redirect bị từ chối, 503 giữ status và che body. |
| `TestDesearchSearch`, `TestDesearchBalanceProbe` | GET có query/offset và raw key, cap và normalize đúng, offset sai không gọi upstream, 401 che key, 302 không follow. Key mới và đã lưu cùng probe balance. |

[Provenance và số liệu](releases/v0.5.131.md#đợt-5--origin-kiro-grok-audio-và-desearch)

## Parity v0.5.131 đợt 6

| Ca | Expected / actual |
| --- | --- |
| Gemini Live WebSocket | Setup ack, audio PCM exact length, stream endpoint, timeout từng phase, cancel, transcript và normal close qua mock. TEXT khác AUDIO theo model. Decoder WAV synthetic qua. |
| Usage stats sparse windows | 7d giữ đúng cutoff inclusive. Node/Go cùng seed và sáu window. Codex/OpenCode Go quota giữ window, reset và các trạng thái đã kiểm. |
| Codex native URL | JSON/SSE HTTPS public-like trả usage và link. URI không hợp lệ hoặc mang credential trả lỗi. URL-only binary không có success row và gateway không tải URL. |
| Media quota failover | Cùng fixture hai account cho ba tuyến. Kiểm scopes, số hit, pin, active cooldown, terminal 429/Retry-After, cancel và usage. Query Desearch NFKC + CR/LF cho `AB+C`. |

[Chi tiết và SHA](releases/v0.5.131.md#đợt-6--gemini-live-dashboard-ảnh-url-và-failover-media)

## Parity v0.5.131 đợt 7

| Ca | Expected và actual |
| --- | --- |
| `typedCustomModels.test.ts`, `pickerData.test.ts`, Chromium | Sáu kind chọn đúng hàng khi collision. Lưu và reload custom System One trên Smart Router, mock xác nhận model. JEV 1.13 mặc định, JEV 1.14 vẫn dùng được. |
| `TestColdCustomCapsPreserveImageOnChatWire`, `TestPersistedCustomModelCapabilitiesOnColdAndWarmLookup` | Ảnh history tới upstream ngay request đầu với vision true. Prefix và ID cùng resolve, false không ghi đè inferred capability. Update và delete retire cache, bỏ null/string và typed sibling. |
| `TestGLM54MediaCapabilities` | Vision, video, PDF, thinking và context window trên glm và glm-cn và static ZCode. GLM-5 giữ cờ cũ. |
| `TestFishConfiguredTTSAndAccountRecovery`, `TestSpeechRecoveryKeepsConcurrentCooldownAndSiblingLock` | Native Fish nhận header model, suffix/body voice, default, JSON và binary. Redirect bị chặn, probe giữ trạng thái, success xóa lock hết hạn, sibling và cooldown mới vẫn active. |
| `TestNativeMediaQuotaFailover` | 30 ca cho ba tuyến, gồm header-only 75, header/body 75/91, body-only, không có window, scope request/model/account, pin và hủy. TTL SQLite slot terminal cùng giá trị 91 với header. |
| `TestReview6TTSTruncatedAfterCommit` | Thiếu audio hoặc lỗi ghi client giữ lượt đã commit và 0 usage. Audio đủ ghi đúng 1 hàng. |

[SHA và bằng chứng](releases/v0.5.131.md#đợt-7--picker-capabilities-tts-và-hai-lỗi-media)

## Parity v0.5.131 đợt 8

| Ca | Expected và actual |
| --- | --- |
| `TestHuggingFaceImageWire`, `TestHuggingFaceFalImageDownload` | 17 subtest cho T2I batch, Qwen/FLUX edit, self-hosted JSON/binary, lỗi trước upstream, redirect, kết quả URL và origin. Chỉ đếm usage khi đã trả ảnh. |
| `TestForwardMistralCallSource`, `TestMistralCallSourceThroughChatAndResponsesHandlers` | 11 subtest xác nhận API/Vibe, Chat/Responses, call_source rỗng hoặc do client khai báo và metadata khác. |
| `TestTailscaleDaemonStatusCommand`, `TestWatchdog*` | CLI chạy với argv `status --json`. Fixture Go phủ daemon vắng, chưa login, running và phục hồi funnel. Node skip ba ca Linux. |
| `TestNativeMediaQuotaFailover` | 42 subtest trên ba tuyến, thêm header sai có/thiếu delay, request scope sai và HTTP-date. Header và cooldown theo từng slot, slot trước giữ 60. |
| `TestReview6TTSTruncatedAfterCommit` | 7 subtest. JSON/binary rỗng, upstream cắt và lỗi ghi client giữ một hit, 0 hàng usage success và không phục hồi health. Audio đủ ghi đúng một thành công. |

[SHA và bằng chứng](releases/v0.5.131.md#đợt-8--huggingfacefal-mistral-vibe-watchdog-và-hai-ca-media)

## Parity v0.5.131 đợt 9

| Ca | Đối chứng |
| --- | --- |
| `TestProxyConnectDoesNotReplayPOST`, `TestProxySendOnce*`, `TestComboStreamTransportFailureAfterCommit` | Một POST khi upstream nhận body rồi mất kết nối hoặc đã gửi 200 rồi cắt body. Route một lần giữ 307/403. Chat/Messages/Responses sau commit không gọi slot dự phòng. |
| `TestNvidiaConfiguredSpeechWire` | Mock NVIDIA kiểm endpoint, model, voice body/suffix/default, URL override và WAV. |
| `TestHuggingFaceImageWire/batch*` | Fal T2I nhận 2, 2.0, chuỗi 2 và max 8. Count quá max, phân số hoặc sai kiểu dừng trước upstream với lỗi n. |
| `TestUsageStatsMidnightMixedTimestampPrecision`, HTTP Usage | Nửa đêm UTC và America/Los_Angeles, bốn kỳ thống kê và bốn provider. Go fixture riêng parse/fetch quota GLM. |
| Node Muse host-only và watchdog | Hai ca cookie giả qua. Linux procps/dash not-run. |

[Chi tiết và SHA](releases/v0.5.131.md#đợt-9--bàn-giao-phạm-vi-v05131)
