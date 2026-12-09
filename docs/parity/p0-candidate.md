# Kết quả ứng viên P0

Chạy ngày 2026-12-09 trên darwin/arm64 với Node v24.22.3 và Go 1.27.4. Harness dùng SQLite tổng hợp, process riêng và profile network giới hạn outbound về loopback. Bản Node dùng build có sẵn từ cùng mã nguồn v0.5.128. Phần chênh giữa commit Node và nhánh harness ban đầu chỉ nằm trong `tests/parity/`.

| Thành phần | SHA |
| --- | --- |
| Node v0.5.128 | `1f3117cd4102fa576654301a7d7f7b207361492b` |
| Go sau Batch 1 | `d54c763f20ee335fdd452599ab351ce8fb92bb6c` |
| Harness ban đầu (repo Node) | `db68c148a0160b7bdafbcb3c16b748348b3138d8` |
| Go fix phạm vi 429 | `a391c33cd8a5aa65bf024c18aeebd2d94d68898e` |
| Go fix unknown model | `c2095aeeab976b74561883a38a410da243748534` |
| Go fix nhánh combo hết ngân sách | `abaa3423eb6650e60592cd9b29cecfdbeb378616` |
| Go ứng viên và harness đã đo | `1ee6873ee41a444e5af252daf28be5a824c2a6b8` |

Bốn assertion trượt từ batch trước đều qua. [Ma trận đầy đủ](p0-candidate-matrix.md) có 137 hàng, 11 hàng quan sát và 1 hàng chưa chạy về Ollama NDJSON. Node đạt 96 và trượt 0 assertion. Go đạt 126 và trượt 0, tính cả T-006. Tất cả ca có kết quả. Những kỳ vọng khác nhau giữa Node và Go được ghim theo từng stack và ghi trong [backlog](bugs.md).

| Kiểm tra | Kết quả |
| --- | --- |
| T-005 quyền và allowlist | Node và Go đều 12/12. Chỉ kiểm tra fixture phòng thủ trên bản đã có fix quyền |
| T-006 SQLite | 29/29. Hai lần `integrity_check` đều `ok`. Go giữ bảng, cột và số hàng cấu hình của Node. Schema Go bổ sung 14 bảng và 167 trường tính cả các bảng mới. [Chênh lệch schema](p0-candidate-schema.json) |
| Rollback | Snapshot Node giữ nguyên hash. Sau khi Node khởi động từ snapshot, inference thành công và model ngoài allowlist vẫn nhận 403 |
| Go package liên quan | 9/9 package. 10.020 test/subtest qua, 0 trượt, 22 skip tại runtime. Regex dưới loại probe live và hai test có đích ngoài loopback |
| Go race | 3/3 package. 81 test/subtest qua, 0 trượt |
| Go integration | 2/2 package. 530 test/subtest qua, 0 trượt, đã lọc probe live bằng regex |
| Node test hợp đồng | 4 file, 96/96 test |

Các kết quả trên dùng lệnh trong [runbook](p0-runbook.md) và các lệnh sau từ root Go. Số test Go đếm sự kiện `pass` có trường `Test` trong output JSON, bao gồm subtest.

```bash
profile=docs/parity/harness/loopback.sb
sandbox-exec -f "$profile" go test \
  ./internal/middleware ./internal/handlers ./internal/handlers/chat \
  ./internal/handlers/dashboard ./internal/handlers/media ./internal/db \
  ./internal/proxy ./internal/proxy/executor ./internal/translator \
  -count=1 -json \
  -skip 'CodexResetCreditsAreLive|^TestLive|^TestHandleAudioVoices_elevenlabs$|^TestForwardQoder_UnknownModelNamesTheModel$'

sandbox-exec -f "$profile" go test -race \
  ./internal/handlers ./internal/handlers/chat ./internal/middleware \
  -run 'ManagementRoutes|InferenceRoutesApplyImported|NodeKeyAccessUsesResolved|ComboStreamTransportFailure|DashboardAuthRejectsInferenceKeys|UnresolvedModels|RateLimitScope|ComboRequestScoped|ModelScoped|SingleModelFromCombo' \
  -count=1 -json

sandbox-exec -f "$profile" go test -tags=integration -count=1 -json \
  ./internal/integration/... -skip 'TestLive|LiveFeed|OpenCode.*Probe'

# Lần đo lịch sử dùng npm install trong scratch. Tag nguyên bản không có lockfile.
# Quy trình hiện tại chạy npm ci qua prepare-node.sh trong p0-runbook.md.
(cd "$NODE_SRC/tests" && sandbox-exec -f "$GO_SRC/$profile" ./node_modules/.bin/vitest run \
  unit/key-access.test.js unit/key-access-migration.test.js unit/key-access-handlers.test.js unit/dashboard-guard.test.js)
```

Lần chạy Go rộng đầu tiên phát hiện nhánh combo hết ngân sách và hai test cố dùng DNS ngoài loopback. Nhánh combo đã sửa ở `abaa3423`. `TestHandleAudioVoices_elevenlabs` và `TestForwardQoder_UnknownModelNamesTheModel` được lọc theo tên khi chạy lại. Mục [smoke](cases.md) ghi phần chưa chạy với client, provider và môi trường thật.

Raw output của lần đo giữ ở scratch cục bộ `$PARITY_WORK`. Các commit ở máy cục bộ, chưa push hoặc deploy.
