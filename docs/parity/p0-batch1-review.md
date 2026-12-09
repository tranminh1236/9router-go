# P0 batch 1 — phân quyền, allowlist và streaming

Ngày 2026-12-09. Các commit Go nằm trong worktree `../parity-b3289892876b/go-p0`, nhánh `p0/batch1-security-integrity`. Repository `tranminh1236/9router-go` dành cho nghiệm thu.

| Thành phần | Mốc |
| --- | --- |
| Node v0.5.128 | `1f3117cd4102fa576654301a7d7f7b207361492b` |
| Go v1.9.18, luqman-v1/9router-go | `2169b7039c21ab27e5ba480899c2e0654ebc871e` |
| Harness ban đầu | `cd4216f81a671214b2bc3cbe214d5287647a17e0` |
| Harness kiểm tra lại | `57f98064` |
| Go trong ma trận đầy đủ | `6fc796ec614fb6a7484878941aebb3ffd7494f8f` |
| Go sau sửa | `d54c763f20ee335fdd452599ab351ce8fb92bb6c` |

File giấy phép MIT của Go giữ nguyên từ tag v1.9.18. Các commit Go theo thứ tự gồm `796ccd24` cho quyền quản trị, `bbe1b09a` cho model policy, `b0a30c5d` cho response commitment, `84aba04a` cho fixture integration, `97e53749` cho backup/restore, `6cd8a998` cho mã lỗi khi kết nối upstream bị ngắt và `6fc796ec` cho thứ tự resolve model của key không bị giới hạn. Commit cuối `d54c763f` cập nhật assertion integration cho mã lỗi theo Node.

## Quy tắc đã kiểm tra

| Điểm thực thi | Quy tắc P0 |
| --- | --- |
| Dashboard, OAuth quản trị, usage và xuất dữ liệu, CLI tools, Headroom, audit, catalog sync và nhật ký vận hành | Phiên quản trị hoặc CLI token. Khi người vận hành tắt đăng nhập, dashboard mở vẫn nhận yêu cầu không mang thông tin xác thực. Yêu cầu chỉ mang inference key bị từ chối. |
| Quản trị bắt buộc xác thực | Control routes như restart, shutdown, pprof và quản lý blocklist cần phiên hoặc CLI token. Backup cũng chấp nhận mật khẩu được handler kiểm tra lại. Ba route bảo trì dữ liệu giữ chế độ dashboard mở hiện có. |
| Inference và tự phục vụ | Inference key tiếp tục xác thực engine và các route tự phục vụ. Public health, đăng nhập và callback giữ vai trò khởi tạo/xác thực phiên. |
| Allowlist SQLite kiểu Node | So khớp không phân biệt hoa thường trên model đã resolve cùng provider. Combo có định danh riêng, cấp quyền qua combo và dùng thành viên do người vận hành cấu hình. Để gọi thành viên trực tiếp cần cấp model đó. Capacity adapter chỉ được thêm model vốn đã được phép. Web search/fetch kiểm tra định danh provider. Danh sách rỗng hoặc lỗi JSON của key bị giới hạn từ chối toàn bộ. Lỗi đọc policy trả 503. |
| Tương thích cấu hình Go | Rule dạng pattern đã cấu hình giữ matcher và quyền từ plan hiện có. Nếu key có pattern riêng, dùng cấu hình Go đó. Nếu không có pattern riêng và có giới hạn kiểu Node, áp chính sách exact. Key cũ không có policy dùng mặc định hiện có. Backup giữ dạng chính sách qua restore. |
| Streaming | Account, proxy và combo có thể fallback trước commit. Sau commit, vòng fallback dừng và nhánh giao thức hiện tại kết thúc stream. SSE Chat chấm dứt bằng một lỗi và một `[DONE]` cho ca đứt kết nối. Messages phát `event: error` và Responses phát `response.failed` trên ca loopback. Cancellation vẫn truyền tới upstream. |

## Chạy lại

Chạy từ root của worktree Node sau khi có `.next` và `node_modules` của baseline. Worktree Go cần `web/dist` để build asset nhúng. Lần chạy ghi dưới đây dùng Go 1.25.5 và Node 24.22.3 trên darwin/arm64. Các port trong ví dụ cần rảnh.

```sh
export GO_SRC="$(cd ../parity-b3289892876b/go-p0 && pwd)"
export GO_SHA="$(git -C "$GO_SRC" rev-parse HEAD)"
export PARITY_WORK="$(mktemp -d /tmp/9router-p0-review.XXXXXX)"
export GO_BIN="$PARITY_WORK/9router-go"
export NODE_PORT=22228 GO_PORT=22230 MOCK_PORT=22999

(cd "$GO_SRC" && go build -o "$GO_BIN" ./cmd/9router-go)
bash tests/parity/run-all.sh
node tests/parity/t006.mjs --work "$PARITY_WORK" --repo "$PWD" \
  --go-bin "$GO_BIN" --go-src "$GO_SRC"
node tests/parity/compare.mjs --work "$PARITY_WORK"
```

Đặt `CASES='T-003 T-004 T-004f T-005'` cho lần chạy rút gọn. T-006 tự mở stub loopback, dùng các bản sao SQLite tổng hợp và dừng các process của mình. Probe admin write dùng payload không hợp lệ. Bài kiểm tra quyết định dựa trên HTTP status, một lần upstream được gọi, nội dung SSE và trạng thái quyền sau restore.

```sh
cd "$GO_SRC"
go test ./internal/middleware ./internal/handlers ./internal/handlers/chat \
  ./internal/handlers/dashboard ./internal/handlers/media ./internal/db \
  ./internal/proxy ./internal/proxy/executor ./internal/translator \
  -count=1 -skip 'CodexResetCreditsAreLive|^TestLive'
go test -race ./internal/handlers ./internal/handlers/chat ./internal/middleware \
  -run 'ManagementRoutes|InferenceRoutesApplyImported|NodeKeyAccessUsesResolved|ComboStreamTransportFailure|DashboardAuthRejectsInferenceKeys' \
  -count=1
go test -tags=integration -count=1 ./internal/integration/... \
  -skip 'TestLive|LiveFeed|OpenCode.*Probe'
```

Ca hợp đồng Node trong `tests` chạy bằng `./node_modules/.bin/vitest run unit/key-access.test.js unit/key-access-migration.test.js unit/key-access-handlers.test.js unit/dashboard-guard.test.js`.

## Kết quả và phần còn mở

| Ca | Node | Go | Bằng chứng chính |
| --- | ---: | ---: | --- |
| T-003 | 10/10 | 10/10 | SSE thành công, lỗi kết nối và cancellation |
| T-004 | 7/7 | 7/7 | Một lần gọi upstream, giữ nguyên phần đầu, một lỗi `gateway_timeout`, một `[DONE]` cuối |
| T-004c | 1/1 | 1/1 | Fallback qua provider khác |
| T-004f | 3/3 | 3/3 | Fallback sau 503 trước commit và chỉ một model sinh nội dung. Số `[DONE]` quan sát được lần lượt là 0 và 1 khi fallback qua giao thức khác. |
| T-005 | 12/12 | 12/12 | Từ chối quyền quản trị của inference key, phiên quản trị hoạt động, combo được cấp và model ngoài allowlist bị từ chối |
| T-006 | Luồng liên thông | 25/25 | SQLite do Node ghi, Go mở/export/restore, kiểm tra quyền sau restore, rồi rollback về bản Node |

Ma trận đầy đủ có 109 hàng, trong đó có 10 quan sát và một ca chưa chạy. Node đạt 73 assertion. Go đạt 94 và trượt 4 assertion đã có ở baseline. T-001 còn khác ở unknown-model passthrough. T-004b và T-004d còn khác ở fallback khi gặp 429 cùng provider. T-004e ghi nhận khác biệt về mã trạng thái khi hết account và khi cooldown. Các khác biệt 429 account-vs-model và unknown-model chuyển sang batch sau. [Ma trận đã làm sạch](./p0-batch1-matrix.md)

Bản Go cuối chạy lại T-003, T-004, T-004f, T-005 và T-006 với kết quả như bảng. Chín package Go liên quan và bộ race ở trên đều đạt trên SHA của ma trận đầy đủ. Suite integration trên SHA cuối đạt ở cả hai package sau khi lọc probe live như trong lệnh. Ca ghi log khi provider node hết hạn được chạy lại sau khi khôi phục thứ tự resolve. Ca ngắt stream integration đã kiểm tra mã lỗi theo hợp đồng Node.

Bộ hợp đồng Node chọn lọc đạt 96/96. Báo cáo baseline lưu kết quả cả suite Node. Lần này chạy bộ hợp đồng chọn lọc để tập trung vào thay đổi P0. Lần chạy rộng `go test ./... -count=1 -skip 'CodexResetCreditsAreLive|^TestLive'` trước các commit hoàn thiện gặp bốn nhóm lỗi môi trường đã ghi ở baseline gồm `browserlogin`, `daemon`, `proc` và `proxy/executor/mcodelease`. Các bài contract và race P0 dùng DB, khóa và upstream loopback tổng hợp.

Chưa có chứng cứ nghiệm thu với provider thật, PostgreSQL, dashboard qua trình duyệt hoặc luồng Ollama NDJSON ghi ở T-003. PostgreSQL vào backlog. Các commit và kết quả hiện ở máy cục bộ.
