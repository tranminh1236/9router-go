# Node vs Go parity matrix

Node `1f3117cd4102fa576654301a7d7f7b207361492b` vs Go `6fc796ec614fb6a7484878941aebb3ffd7494f8f`. ✅ pass · ❌ fail · 👁 observe (recorded, not asserted) · ⏭ not-run

**4 parity breaks** out of 109 checks. Node 73P/0F, Go 94P/4F.


## T-001 — Routes, JSON contract, models/count_tokens

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| models status | ✅ pass | ✅ pass | `200` | `200` |
| models content-type is JSON | ✅ pass | ✅ pass | `true` | `true` |
| models payload is a non-empty list | ✅ pass | ✅ pass | `true` | `true` |
| models without a key | 👁 observe | 👁 observe | `200` | `401` |
| chat completions status | ✅ pass | ✅ pass | `200` | `200` |
| chat returns application/json | ✅ pass | ✅ pass | `true` | `true` |
| chat content | ✅ pass | ✅ pass | `pong` | `pong` |
| chat usage has total_tokens | ✅ pass | ✅ pass | `true` | `true` |
| messages status | ✅ pass | ✅ pass | `200` | `200` |
| messages is an Anthropic message | ✅ pass | ✅ pass | `message` | `message` |
| messages content text | ✅ pass | ✅ pass | `pong` | `pong` |
| count_tokens status | ✅ pass | ✅ pass | `200` | `200` |
| count_tokens returns input_tokens | ✅ pass | ✅ pass | `true` | `true` |
| responses status | ✅ pass | ✅ pass | `200` | `200` |
| responses object | ✅ pass | ✅ pass | `response` | `response` |
| responses carries the text | ✅ pass | ✅ pass | `pong` | `pong` |
| unknown model is a 4xx | ✅ pass | ❌ fail | `true` | `false` |
| unknown model error is JSON | ✅ pass | ✅ pass | `true` | `true` |
| unknown model error has .error | ✅ pass | ✅ pass | `true` | `true` |
| root /chat/completions status | 👁 observe | 👁 observe | `404` | `200` |
| /api/v1/chat/completions status | 👁 observe | 👁 observe | `200` | `404` |

## T-002 — JSON/SSE/tool-call contract

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| tool call finish_reason | ✅ pass | ✅ pass | `tool_calls` | `tool_calls` |
| tool call keeps id | ✅ pass | ✅ pass | `true` | `true` |
| tool call arguments parse | ✅ pass | ✅ pass | `[object Object]` | `[object Object]` |
| streamed tool call has deltas | ✅ pass | ✅ pass | `true` | `true` |
| streamed tool arguments parse | ✅ pass | ✅ pass | `[object Object]` | `[object Object]` |
| empty-args tool call status | ✅ pass | ✅ pass | `200` | `200` |
| empty-args tool call finishes | ✅ pass | ✅ pass | `tool_calls` | `tool_calls` |
| empty arguments stay a string | ✅ pass | ✅ pass | `` | `` |
| stream text | ✅ pass | ✅ pass | `pong` | `pong` |
| stream ends with one [DONE] | ✅ pass | ✅ pass | `1` | `1` |
| stream last event is [DONE] | ✅ pass | ✅ pass | `[DONE]` | `[DONE]` |
| finish_reason precedes [DONE] | ✅ pass | ✅ pass | `true` | `true` |
| stream usage chunk present | 👁 observe | 👁 observe | `true` | `false` |
| multi-turn tool_result status | ✅ pass | ✅ pass | `200` | `200` |
| multi-turn tool_result reply | ✅ pass | ✅ pass | `pong` | `pong` |
| keyword-name schema status | ✅ pass | ✅ pass | `200` | `200` |
| schema property names survive the hop | ✅ pass | ✅ pass | `true` | `true` |

## T-003 — Stream success/failure/cancel + HTML body

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| successful SSE has exactly one [DONE] | ✅ pass | ✅ pass | `1` | `1` |
| successful SSE ends with [DONE] | ✅ pass | ✅ pass | `[DONE]` | `[DONE]` |
| mid-stream failure carries an error frame | ✅ pass | ✅ pass | `true` | `true` |
| mid-stream failure does not report a clean finish | ✅ pass | ✅ pass | `true` | `true` |
| mid-stream failure ends with one [DONE] | ✅ pass | ✅ pass | `1` | `1` |
| HTML upstream body is rejected, not passed off as success | ✅ pass | ✅ pass | `true` | `true` |
| HTML rejection is a JSON error | ✅ pass | ✅ pass | `true` | `true` |
| cancel: upstream request was opened | ✅ pass | ✅ pass | `true` | `true` |
| cancel: client abort ended the local stream | ✅ pass | ✅ pass | `true` | `true` |
| cancel: upstream stream is released | ✅ pass | ✅ pass | `true` | `true` |
| Ollama NDJSON fixture (B-003) | ⏭ not-run | ⏭ not-run | `not-run` | `not-run` |

## T-004 — Post-token failure must not fail over

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| post-token failure does not fall back to the next model | ✅ pass | ✅ pass | `1` | `1` |
| post-token failure does not splice two answers | ✅ pass | ✅ pass | `false` | `false` |
| post-token failure preserves the first model output | ✅ pass | ✅ pass | `par` | `par` |
| post-token failure emits one error frame | ✅ pass | ✅ pass | `1` | `1` |
| post-token socket loss uses the gateway timeout code | ✅ pass | ✅ pass | `gateway_timeout` | `gateway_timeout` |
| post-token failure emits one [DONE] | ✅ pass | ✅ pass | `1` | `1` |
| post-token failure ends with [DONE] | ✅ pass | ✅ pass | `[DONE]` | `[DONE]` |

## T-004b — Combo fallback within one provider

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| combo fallback returns the second model | ✅ pass | ❌ fail | `pong` | — |
| combo fallback tries the overloaded model first | ✅ pass | ✅ pass | `overload` | `overload` |
| combo fallback ends on the healthy model | ✅ pass | ❌ fail | `echo` | `overload` |
| combo fallback upstream call count | 👁 observe | 👁 observe | `3` | `4` |

## T-004c — Combo fallback across providers

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| cross-provider combo fallback succeeds | ✅ pass | ✅ pass | `pong` | `pong` |

## T-004d — Streamed combo fallback

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| streamed combo fallback text | ✅ pass | ❌ fail | `pong` | `` |
| streamed combo fallback answers once | ✅ pass | ✅ pass | `1` | `1` |

## T-004e — All-accounts-exhausted and cooldown

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| all-accounts-exhausted reports an error | ✅ pass | ✅ pass | `true` | `true` |
| all-accounts-exhausted status | 👁 observe | 👁 observe | `503` | `429` |
| all-accounts-exhausted upstream calls | 👁 observe | 👁 observe | `2` | `2` |
| cooldown retry status | 👁 observe | 👁 observe | `503` | `502` |
| cooldown retry upstream calls (cumulative) | 👁 observe | 👁 observe | `2` | `2` |

## T-004f — Stream fallback after pre-commit 503

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| 503 before commit reaches the spare model | ✅ pass | ✅ pass | `echo` | `echo` |
| only the spare model produces output | ✅ pass | ✅ pass | `pong` | `pong` |
| pre-commit fallback does not duplicate [DONE] | ✅ pass | ✅ pass | `true` | `true` |
| pre-commit cross-protocol fallback [DONE] count | 👁 observe | 👁 observe | `0` | `1` |

## T-005 — API keys, admin boundary, secret hygiene

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| valid key is served | ✅ pass | ✅ pass | `200` | `200` |
| invalid key is 401 | ✅ pass | ✅ pass | `401` | `401` |
| missing key is 401 | ✅ pass | ✅ pass | `401` | `401` |
| restricted key may call its allowed combo | ✅ pass | ✅ pass | `200` | `200` |
| restricted key is denied a model outside its allow list | ✅ pass | ✅ pass | `403` | `403` |
| client key cannot read the admin API | ✅ pass | ✅ pass | `401` | `401` |
| client key cannot read dashboard settings | ✅ pass | ✅ pass | `401` | `401` |
| client key is denied before admin write validation | ✅ pass | ✅ pass | `401` | `401` |
| dashboard login succeeds | ✅ pass | ✅ pass | `200` | `200` |
| dashboard session can read the admin API | ✅ pass | ✅ pass | `200` | `200` |
| admin API response contains no client or upstream secret | ✅ pass | ✅ pass | `` | `` |
| error bodies echo no secret | ✅ pass | ✅ pass | `` | `` |

## T-006 — SQLite backup/restore across Node and Go

| Check | Node | Go | Node actual | Go actual |
|---|---|---|---|---|
| Node writes a completion on the fixture DB | ↔ flow | ✅ pass | `—` | `200` |
| Node DB integrity_check | ↔ flow | ✅ pass | `—` | `ok` |
| Node DB has the fixture connections | ↔ flow | ✅ pass | `—` | `3` |
| Node DB has written usage history | ↔ flow | ✅ pass | `—` | `true` |
| Go serves a completion from the Node-written DB | ↔ flow | ✅ pass | `—` | `200` |
| Go answer carries the mock content | ↔ flow | ✅ pass | `—` | `true` |
| Go enforces imported SQLite allowlist | ↔ flow | ✅ pass | `—` | `403` |
| Go dashboard login on the migrated DB | ↔ flow | ✅ pass | `—` | `true` |
| Go backup export succeeds | ↔ flow | ✅ pass | `—` | `200` |
| Go reads the Node provider connections | ↔ flow | ✅ pass | `—` | `3` |
| backup contains api keys | ↔ flow | ✅ pass | `—` | `2` |
| backup contains combos | ↔ flow | ✅ pass | `—` | `5` |
| Go did not drop or rename Node tables | ↔ flow | ✅ pass | `—` | `true` |
| Go did not lose config rows | ↔ flow | ✅ pass | `—` | `true` |
| fresh Go data dir starts empty | ↔ flow | ✅ pass | `—` | `0` |
| Go restore accepts the export | ↔ flow | ✅ pass | `—` | `200` |
| restore reports success | ↔ flow | ✅ pass | `—` | `true` |
| restored connection count matches | ↔ flow | ✅ pass | `—` | `3` |
| restored provider node count matches | ↔ flow | ✅ pass | `—` | `2` |
| restored api key count matches | ↔ flow | ✅ pass | `—` | `2` |
| restored combo count matches | ↔ flow | ✅ pass | `—` | `5` |
| restored Go instance serves traffic | ↔ flow | ✅ pass | `—` | `200` |
| restored Go instance enforces the allowlist | ↔ flow | ✅ pass | `—` | `403` |
| restored Go instance serves the allowed combo | ↔ flow | ✅ pass | `—` | `200` |
| rollback to the Node snapshot still serves traffic | ↔ flow | ✅ pass | `—` | `200` |

## Parity breaks

- **T-001 · unknown model is a 4xx** — expected `true`; Node: pass (`true`), Go: fail (`false`)
- **T-004b · combo fallback returns the second model** — expected `"pong"`; Node: pass (`"pong"`), Go: fail (`undefined`)
- **T-004b · combo fallback ends on the healthy model** — expected `"echo"`; Node: pass (`"echo"`), Go: fail (`"overload"`)
- **T-004d · streamed combo fallback text** — expected `"pong"`; Node: pass (`"pong"`), Go: fail (`""`)
