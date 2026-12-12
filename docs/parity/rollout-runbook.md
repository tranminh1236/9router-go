# Rollout runbook — G25b

Tài liệu này ghi **trình tự chạy** một lần chuyển đổi từ Node sang bản Go, và
**cái gì chặn từng bước**. Bằng chứng đo thuộc `docs/parity/delivery-ledger.md`.

Nguyên tắc chung: mọi bước dưới đây chỉ chạy trên **state synthetic**. Bước nào
chạm dữ liệu thật, deployment thật hay client thật đều có gate riêng, và
approval của plan không đủ để vượt gate đó.

## Trước khi chạy bất cứ gì

| Điều kiện | Vì sao |
| --- | --- |
| Một cặp gateway Node + Go, mỗi bên port/data/home/config **riêng** | Dùng chung DB là downgrade schema trên dữ liệu đang phục vụ, và làm mọi phép so sánh vô nghĩa |
| Snapshot nguồn lấy bằng `VACUUM INTO`, không copy tệp | DB chạy WAL; copy `data.sqlite` bỏ sót mọi ghi còn trong `-wal` |
| Không có biến môi trường nào trỏ vào home thật | Test và rehearsal phải cách ly; xem baseline P0 trong delivery ledger |
| Node runtime thật **không** nằm trong test | Rollback hợp lệ phải giữ được nó; rehearsal không được dừng nó |

Kiểm tra nhanh trước khi tin một lần chạy:

```bash
GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off go test ./internal/handlers/dashboard/ -run 'TestG05' -count=1
```

## Bước 1 — rehearsal synthetic

Corpus phải phủ **cả bốn** trạng thái quyền truy cập, cộng các trường hợp dễ
mất dữ liệu âm thầm:

| Trạng thái | Payload Node | Kỳ vọng trong Go |
| --- | --- | --- |
| unrestricted | `access:{restricted:false, allow:[]}` | 0 bản ghi |
| restricted-empty | `access:{restricted:true, allow:[]}` | đúng một bản ghi `!*` |
| restricted-list | `access:{restricted:true, allow:[m1,m2]}` | một bản ghi mỗi model |
| malformed | hàng không có `id`, `access` sai kiểu | bị bỏ qua, **không** abort cả import |

Thêm alias/combo grants, proxy binding, và một header vượt trần G17 (20 header
hoặc 8192 byte/giá trị) để chắc báo cáo bắt được nó.

Ba lần chạy, ba kỳ vọng khác nhau:

1. **Dry run** (`?dryRun=1`) — ghi **0 byte**. Đếm row trước/sau trên cả bốn
   bảng; một hàng tăng là hỏng.
2. **Apply** lần đầu — atomic. Nếu lỗi giữa chừng, đích phải y nguyên trạng
   thái trước apply; không được có hàng nửa vời.
3. **Apply** lần hai — idempotent. Cùng corpus, cùng số hàng, không nhân đôi.

Báo cáo dry-run được dán vào ticket và log, nên nó **không được** chứa giá trị
credential. Nó phải nêu tên được thứ sai (`incompatible_header_limit` kèm
`connectionId`, `headerName`, `length`), nếu không thì không hành động được.

Test pin toàn bộ bước này: `TestG05RehearsalRoundTrip`,
`TestG05RehearsalFailureKeepsTargetUnchanged`,
`TestG05RehearsalReportHasNoSecrets`.

## Bước 2 — allow/deny và routing

Rehearsal đếm hàng chỉ nói DB đúng. Nó không nói gateway **hành xử** đúng. Bước
này lái request thật vào mock và so:

- `/v1/models`, Chat, Messages, Responses, media — mỗi đường một lần.
- Key restricted-empty phải bị từ chối ở **mọi** đường, kèm `model_not_allowed`.
- Storage failure phải đóng quyền (503), không mở.
- Combo grant không được cấp quyền gọi trực tiếp leaf model.
- Strict proxy lỗi phải trả 502 và **không** có direct dial nào tới upstream.

Đếm row không thay được bước này: một hàng đúng chỗ với router sai thứ tự sẽ
vẫn cho qua.

## Bước 3 — backup, restart và rollback

1. Ghim binary theo SHA và SHA-256, Node theo tag/SHA và lockfiles, harness theo Git tree. Lưu artifact, runtime pins, cấu hình và đường dẫn khôi phục trong ledger. Đặt Go và Node ở port/home/data/config riêng.
2. Với rehearsal synthetic, T-006 checkpoint WAL khi process Node đã dừng rồi copy fixture và xác minh hash. Với dữ liệu vận hành sau khi được cấp quyền, chặn ghi tại điểm chuyển traffic rồi dùng VACUUM INTO để tạo snapshot SQLite nhất quán. Ghi hash, giữ snapshot gốc offline và bảo vệ quyền file. Backup cấu hình từ dashboard là bước riêng, cần phiên/password được cấp.
3. Sau khi khôi phục trên bản sao Go, kiểm tra integrity_check, health, model list, inference được phép và bị từ chối, session/CLI gate, và restore policy. Giữ requireLogin=true và bind loopback/private cho canary. Ghi RTO mục tiêu và thời hạn quan sát do người vận hành chọn.
4. Chỉ chuyển traffic khi các test đạt và operator phê duyệt. Nếu health/policy sai, client lỗi vượt ngưỡng hoặc RTO không đạt, ngừng chuyển traffic và chặn ghi trên Go. Dừng đúng PID/service từ lifecycle của lượt thử. Cho Node chạy từ bản sao snapshot pre-cutover, smoke health/policy rồi chuyển traffic lại.
5. Bảo toàn DB Go sau cutover để đối soát. Snapshot cũ phục hồi tới thời điểm chụp. Usage, cấu hình hoặc key ghi mới sau cutover cần người sở hữu dữ liệu duyệt trước khi replay. Ghi RTO thực, thời điểm chuyển traffic và dữ liệu chưa đối soát.

### Điều kiện rollback Node v0.6.1

Rollback bằng bản sao snapshot SQLite pre-cutover đã checkpoint WAL và xác minh hash. Sau khi Node mở bản sao, kiểm tra `/api/keys/{id}`, quota và expiry cùng ca cho phép và từ chối trước khi chuyển traffic. Node v0.6.1 JSON export bỏ quota và expiry. Import Node chấp nhận JSON Go và bỏ các trường đó, kể cả khi trả 200. Go JSON giữ policy nhưng không sao lưu usage ledger hay carryover. DB mới dựng từ JSON có thể thiếu số đã tiêu. Snapshot Go đầy đủ giữ history và carryover đến thời điểm chụp. Node không tính bảng carryover của Go, vì vậy giữ nguyên snapshot Node riêng cho rollback.

Trước khi bật retention với hạn mức lifetime, lưu snapshot đầy đủ. Khi nâng từ bản Go trước bản sửa retention, chỉ cộng phần history còn giữ và carryover ghi từ bản sửa. Phần đã bị prune trước đó phải đối soát bằng snapshot/ledger có attribution còn lưu. Ghi khoảng lịch sử thiếu trong rehearsal và gate rollout, không dựng số thay thế từ native quota đã reset.

Để writer cũ ghi hết hàng đợi trước cutover. Từ bản sửa vòng bốn, xoay secret, xóa key và restore JSON trên DB Go đang dùng cùng giữ quy thuộc lifetime đã xác minh và dấu retire của mask trong giao dịch đổi key. Giữ các khoản legacy mơ hồ ngoài meter ngay cả khi một key trùng mask bị xóa. Xác minh ID trước khi dùng JSON để khôi phục một key, vì ledger đã quy thuộc cho ID đó vẫn nằm trong DB đích. Đối soát mọi lần xóa hoặc thay thế danh sách đã xảy ra trước bản sửa nếu thiếu căn cứ owner. Backup cấu hình vào DB trống cần snapshot đầy đủ riêng để phục hồi ledger và dấu retire.

PostgreSQL 17.12 có lỗi bootstrap SQLSTATE 42601 trong shim `json(v TEXT)` trên cả Go base và ứng viên được review. Giữ rollout PG17 ở trạng thái chặn đến khi bootstrap và phục hồi trên phiên bản đó được kiểm chứng.

## Bước 4 — gate dữ liệu thật

**Dừng ở đây** nếu chưa được cấp quyền đọc snapshot thật. Approval của
chương trình này không đủ.

Khi có quyền: lập phạm vi riêng, snapshot nhất quán có WAL, giữ source DB không
đổi, sao lưu permissions/Windows ACL cùng dữ liệu, và viết báo cáo không chứa
secret.

## Bước 5 — gate live canary

Cần quyền deployment/provider/account. Port, data, home, config phải tách biệt.
Workload phải đã qua các gate ở trên. Người vận hành chọn client và tỉ lệ
traffic; Node vẫn là đường rollback.

Một canary trên một provider **không** là bằng chứng full parity. Quota, billing
và live access ghi riêng, không bypass gate của provider.

## Bước 6 — gate primary cutover

Cần người dùng xác nhận thao tác chuyển chính. Không tự uninstall, disable hay
restart Node.

Phạm vi chỉ được gọi là "bản Go đầy đủ" khi mọi subsystem task và gate
tray/cloud đa nền tảng đều có bằng chứng. Cloud còn blocked **không** cản một
canary hợp lệ, nhưng cản nhãn đó.

## Trạng thái hiện tại

| Bước | Trạng thái | Chặn bởi |
| --- | --- | --- |
| 1 — rehearsal synthetic | Đã có kiểm tra G05 và T-006 | Gate PG riêng nếu dùng PG |
| 2 — allow/deny + routing | Đạt với mock P0 | Chờ client/provider smoke khi được cấp quyền |
| 3 — restart/rollback | Đạt trong T-006 với artifact ghim | RTO vận hành và dữ liệu sau cutover chờ canary |
| 4 — dữ liệu thật | chưa | chưa được cấp quyền đọc snapshot thật |
| 5 — live canary | chưa | chưa được cấp quyền deployment |
| 6 — cutover | chưa | chưa có xác nhận của người dùng |

Xem [delivery ledger](delivery-ledger.md) cho SHA, evidence synthetic và owner các gate còn mở.
