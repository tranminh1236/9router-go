# Runbook xác minh ứng viên P0

Chạy từ checkout sạch của ref cần review. [Bootstrap](../../BOOTSTRAP.md) và [delivery ledger](delivery-ledger.md) phân biệt snapshot công khai với mốc lịch sử. Dùng macOS có Seatbelt, Bash, curl và lsof. File pin được chọn ghim tag, commit Node, Node/npm, Bun và Go. CI GitHub hiện dùng mặc định `harness/versions.env`. Workflow dùng thư mục scratch riêng với SQLite tổng hợp.

```bash
set -euo pipefail
export GO_SRC="$PWD"
export PARITY_NODE_VERSIONS="${PARITY_NODE_VERSIONS:-versions.env}"
source "docs/parity/harness/$PARITY_NODE_VERSIONS"
export GO_SHA="$(git rev-parse HEAD)"
export PARITY_WORK="$(mktemp -d /tmp/9router-p0-review.XXXXXX)"
export NODE_SRC="$PARITY_WORK/node"
export GO_BIN="$PARITY_WORK/9router-go"
export PARITY_ARTIFACT="$PARITY_WORK/public"
git -c credential.helper= clone --depth 1 --branch "$NODE_TAG" \
  https://github.com/decolua/9router.git "$NODE_SRC"
test "$(git -C "$NODE_SRC" rev-parse HEAD)" = "$NODE_SHA"
test "$(git -C "$NODE_SRC" rev-parse "${NODE_TAG}^{commit}")" = "$NODE_SHA"

# Dùng Node/npm và Go/Bun được ghim trong selector vừa đọc.
bash docs/parity/harness/prepare-node.sh
(cd web && bun install --frozen-lockfile)
make web-build
go build -buildvcs=true -o "$GO_BIN" ./cmd/9router-go
go version -m "$GO_BIN"
sandbox-exec -f docs/parity/harness/loopback.sb bash docs/parity/harness/run-ci-suite.sh
```

`prepare-node.sh` ưu tiên lockfile từ tag upstream. v0.5.128 thiếu cả hai, nên script sao hai lockfile từ `harness/locks/` rồi chạy `npm ci` ở root và ở `tests`. Next build dùng mock CSS Inter cho API-only fixture để bỏ tải font qua mạng. npm tải dependency từ registry công khai. Workflow dùng Go modules theo `go.sum` và Bun frozen lock. Checkout sạch, tag, lock và metadata VCS Go được kiểm tra trước khi gateway khởi động. `go version -m` phải báo đúng revision, toolchain và `vcs.modified=false`.

Dùng thư mục scratch mới mỗi lần. Có thể đổi `NODE_PORT`, `GO_PORT` và `MOCK_PORT` nếu cổng mặc định bận. T-006 mặc định dùng 20232, 20234, 20235 và 20236. Để đổi các cổng T-006, chạy `run-all.sh`, `t006.mjs` với `--node-port`, `--go-port`, `--go-restore-port`, `--node-rollback-port`, rồi `compare.mjs` riêng dưới cùng giới hạn outbound loopback.

`evidence/provenance.json` chứa một cặp SHA, Git tree của harness, hash Go binary/lock/fixture và ID của một lượt chạy. Compare từ chối evidence thiếu, sai ca hoặc sai provenance. Đọc ma trận cùng `T-006.backup-restore.json` và `T-006.schema-delta.json` trong scratch. CI chỉ upload `$PARITY_ARTIFACT/p0-summary.json` gồm revision/hash, đếm assertion, đếm schema và kết quả test Node. Runtime log, backup và fixture SQLite chỉ dùng cục bộ.

## Đổi tag Node

Xác nhận tag và full SHA trên repo chính thức. Đổi `NODE_TAG` và `NODE_SHA` trong một nhánh riêng, rồi xác minh runtime/npm mới. Nếu tag đã có lockfile ở một thư mục, giữ lock của tag đó. Nếu thiếu, tạo lock bằng `npm install --package-lock-only` trên checkout đúng tag và đúng npm, kiểm tra nguồn tải/integrity, rồi lưu lock thay thế ở đường dẫn tương ứng trong harness. Tạo checkout và scratch mới, chạy lại toàn bộ suite, kiểm tra schema lấy trực tiếp từ source và giải thích từng thay đổi hợp đồng theo source tag. Giữ evidence tag trước và cập nhật ledger với cặp SHA và harness tree mới. Thực hiện policy/canary theo [runbook rollout](rollout-runbook.md).

## Node v0.6.1

Dùng `PARITY_NODE_VERSIONS=versions-v0.6.1.env` cho prepare và cả lượt P0. Dùng checkout sạch của tag và riêng một thư mục scratch cho mỗi cặp SHA. Root lock được ghim riêng, test lock dùng chung. [Hồ sơ v0.6.1](releases/v0.6.1.md)

## Node v0.6.2 và nghiệm thu UI

Trên checkout tích hợp có selector và lock từ PR backend #17, chạy `export PARITY_NODE_VERSIONS=versions-v0.6.2.env` **trước** recipe trên. Cùng biến này chọn mốc cho đọc pin, clone/peel tag, prepare và suite. So P0 với ma trận trang, ảnh và kiểm thử browser ở [hồ sơ UI v0.6.2](releases/v0.6.2-ui-vi.md).

Mỗi lượt bàn giao của item 8 ghi khóa repo + SHA và cập nhật hai lane trong [ledger nghiệm thu Node](node-parity-ledger.md). Lịch 09:00 dùng gate hiện hành. Việc đổi CI pin thuộc quyết định tích hợp của PM sau P0, smoke API và QA độc lập.

## Node v0.5.131

Chạy `export PARITY_NODE_VERSIONS=versions-v0.5.131.env` trước recipe. Kho lock giữ riêng root lock v0.5.131 và dùng chung test lock. [Kết quả và SHA](releases/v0.5.131.md)

## Node v0.6.13

Dùng `PARITY_NODE_VERSIONS=versions-v0.6.13.env` để tái lập Item 332. Dùng lock root riêng và lock test dùng chung. [Phạm vi đối chiếu](releases/v0.6.13.md)
