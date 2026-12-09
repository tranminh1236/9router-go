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
