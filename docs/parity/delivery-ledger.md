# Delivery ledger P0 sau HOLD

Xác minh ngày 2026-12-09 trên macOS arm64. Các mốc vẫn cục bộ. [Kết quả trước HOLD](p0-candidate.md)

| Thành phần | Ref |
| --- | --- |
| Node chính thức v0.5.128 | `1f3117cd4102fa576654301a7d7f7b207361492b` |
| Go upstream tag v1.9.18 | `2169b7039c21ab27e5ba480899c2e0654ebc871e` |
| Ứng viên cũ, giữ ở `p0/reviewed-1ee6873e` | `1ee6873ee41a444e5af252daf28be5a824c2a6b8` |
| Hồ sơ cũ, giữ ở `p0/batch1-security-integrity` | `1eb04f5dd8411a2b283a4c25d93e121c5d1771c3` |
| Nền tích hợp, Go upstream checkpoint | `ff1f72287330bb5a2115766dd4f01323b3db227a` |
| Go upstream main quan sát được, ref `refs/p0/upstream-main-observed` | `5aa7a87f6f37d6486eca5842e67e036864464903` |
| Merge bảo toàn hai nhánh | `ed952718c142b3fc0637f2b38c09a6db91caca1f` |
| Go ứng viên đã đo, nhánh `p0/hold-integration` | `24d56d921d5a09a41774c40f47c5483cd4939e0d` |
| Git tree của harness đã đo | `1670f89b09aff0ed8d542bf534eb7e8b729d6e42` |
| SHA-256 binary Go cục bộ | `75693a631fb1e12723390b1f7194f44bd006e5a2b53f8e423cb8305a7e87cd46` |

`git ls-remote` xác nhận tag Go v1.9.18 và main chính thức. Fetch chỉ main upstream công khai vào `refs/p0/upstream-main-observed`, rồi `git merge-base --is-ancestor ff1f7228 refs/p0/upstream-main-observed` trả 0. GitHub công khai xác nhận chữ ký commit `ff1f7228` hợp lệ. Đây là checkpoint upstream `1.9.19-exp.1` mà Reviewer dùng, với 43 commit sau tag gốc. Main quan sát được có thêm bốn commit refactor vault, lease, client setup và schema kể từ checkpoint. Nền đề xuất cho vòng review này là checkpoint đã biết `ff1f7228`. Nếu chủ repo chọn cập nhật đến main upstream mới hơn, merge và chạy lại các gate trên SHA đó.

Conflict duy nhất là `internal/proxy/executor/openai.go` do upstream chuyển phần delivery sang `openai_response.go` ở `9a6f20aa`. Merge giữ bố cục upstream, giữ đường đóng stream khi sạch hoặc shutdown, và chuyển nhánh phát lỗi Anthropic khi transport đứt sau commit vào file delivery mới. Local main và origin/main vẫn ở checkpoint. `git ls-remote --symref` vào repo đích `tranminh1236/9router-go` trả 0 với danh sách refs trống. Đây là nhánh tích hợp local để review, chưa phải thao tác phát hành. Fragment `.changes/0-p0-parity.md` qua điều kiện có fragment. Chủ repo đổi tiền tố 0 sang số PR khi có PR.

## Kiểm chứng trên checkout sạch

Build dùng Node 24.22.3/npm 11.19.1, Go 1.27.4, Bun 1.4.3. Hai lần `npm ci`, Next build với font mock, `bun install --frozen-lockfile`, `make web-build` và build Go đều thành công. Lệnh workflow chạy cục bộ qua Seatbelt. Metadata binary ghi `vcs.revision=24d56d921d5a09a41774c40f47c5483cd4939e0d` và `vcs.modified=false`. Thử dùng binary từ SHA cũ bị chặn trước boot. Compare từ chối khi trộn một file evidence của SHA cũ vào lượt mới. Ba mốc Node/Go/harness và hash artifact có trong [artifact đã làm sạch](p0-hold-summary.json).

| Gate | Kết quả |
| --- | --- |
| Ma trận P0 synthetic | 157 hàng, 96 assertion Node qua, 126 assertion Go qua, 0 trượt. 32 hàng quan sát, 0 hàng bỏ chạy, 0 ca thiếu. 21 quan sát T-007 nằm ngoài tập client P0 |
| Node contract | 4 file, 96 test qua |
| SQLite T-006 | 29/29. Node và Go integrity check đạt, bổ sung 14 bảng và 167 cột tính cả bảng mới, mất 0 cột. Snapshot pre-migration giữ nguyên hash. Restart Node phục vụ được và giữ policy 403 |
| Go package | 9/9 package, 10.092 test/subtest qua, 0 trượt, 29 skip lúc chạy. Regex dưới loại ca live và hai test cần host ngoài loopback |
| Go race chọn lọc | 9 package hoàn tất, 139 test/subtest qua, 0 trượt |
| Go integration lọc probe live | 2/2 package, 530 test/subtest qua, 0 trượt |
| Workflow lint | `actionlint` 1.7.12 exit 0 trên checkout sạch |
| GitHub CI | Chưa chạy. Cần Reviewer hoặc chủ repo chạy actual runner và xem các job Ubuntu, PG, Windows và release scope nếu dùng |

Lệnh build và chạy workflow giống [runbook P0](p0-runbook.md). Lệnh package/race dùng scratch HOME riêng, mạng outbound loopback và Go module cache đã nạp.

```bash
toolchain="$(go env GOROOT)"
profile="$PWD/docs/parity/harness/loopback.sb"
go_offline() {
  test_home="$(mktemp -d /tmp/9router-go-test.XXXXXX)"
  sandbox-exec -f "$profile" env -i PATH="$PATH" HOME="$test_home" \
    GOPATH="$(go env GOPATH)" GOCACHE="$(go env GOCACHE)" \
    GOTOOLCHAIN=local GOPROXY=off GOSUMDB=off "$toolchain/bin/go" "$@"
}
packages=(./internal/middleware ./internal/handlers ./internal/handlers/chat
  ./internal/handlers/dashboard ./internal/handlers/media ./internal/db
  ./internal/proxy ./internal/proxy/executor ./internal/translator)
go_offline test "${packages[@]}" -count=1 -json \
  -skip 'CodexResetCreditsAreLive|^TestLive|^TestHandleAudioVoices_elevenlabs$|^TestForwardQoder_UnknownModelNamesTheModel$'
go_offline test -race "${packages[@]}" -count=1 -json \
  -run 'ManagementRoutes|InferenceRoutesApplyImported|NodeKeyAccessUsesResolved|ComboStreamTransportFailure|DashboardAuthRejectsInferenceKeys|UnresolvedModels|RateLimitScope|ComboRequestScoped|ModelScoped|SingleModelFromCombo|SSECopy|ResponsesKeepAlive'
go_offline test -tags=integration ./internal/integration/... -count=1 -json \
  -skip 'TestLive|LiveFeed|OpenCode.*Probe'
go run github.com/rhysd/actionlint/cmd/actionlint@v1.7.12
```

## Ollama native, ngoài P0

| Client route | Node | Go |
| --- | --- | --- |
| `/v1/chat/completions` | 200 SSE, gọi upstream `/api/chat`, map prompt usage 2, không có `[DONE]` trong fixture | 200 SSE, gọi upstream `/v1/chat/completions`, một `[DONE]` |
| `/v1/api/chat` | 200 NDJSON, hai terminal `done:true` | 200 SSE, một `[DONE]` |
| `/api/v1/api/chat` | 200 NDJSON | 404 |

T-007 ghi observation và chỉ dùng mock. Chỉ đưa native vào kế hoạch khi chủ client xác nhận route, daemon/client version, model tag, cách nhận usage, hành vi cancellation và terminal đúng một lần. Nguồn tại tag Node gồm `open-sse/executors/ollama-local.js`, `open-sse/utils/ollamaTransform.js` và `open-sse/translator/response/ollama-to-openai.js`. Go dùng cấu hình `ollama-local` ở `internal/providers/providers_known.go` qua executor OpenAI-compatible. [Checklist smoke](cases.md)

## Điều kiện còn mở

| Owner | Việc còn mở và điều kiện |
| --- | --- |
| Reviewer độc lập | Chạy lại SHA 24d56d92 bằng runbook, đối chiếu merge, artifact và hai gate provenance, gửi verdict mới |
| Chủ repo | Xác nhận nền bootstrap, rà lịch sử trước public, vô hiệu Pages/release/dispatch chưa dùng, rồi cấp quyền runner GitHub và xác nhận actual CI qua. [Chính sách workflow](public-workflows.md) |
| Chủ client và provider | Cấp client/version, canary URL, key/account test riêng, budget/quota và kỳ vọng usage/SSE. Đo các ca trong checklist sau khi có quyền |
| Chủ dữ liệu và operator | Chọn engine và snapshot canary, bảo vệ quyền DB, phê duyệt RTO/cutover và quyết định đối soát ghi mới. Nếu dùng PG, dùng DB test riêng để đo PG schema và policy cùng PG smoke. [Runbook rollout](rollout-runbook.md) |

LICENSE giữ nguyên Git blob MIT từ tag gốc. Diff được quét mẫu private key, GitHub token, AWS key và khóa provider thường gặp, không có kết quả. Artifact public chỉ có hash, phiên bản và số liệu. Raw logs và DB fixture nằm trong scratch `$PARITY_WORK`. Không có push, deploy hoặc thử provider thật.
