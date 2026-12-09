// P0 parity cases T-001..T-005 for one gateway.
//
// A "check" is either a contract assertion (expected/actual, pass/fail) or an
// observation (kind: "observe"), which always records the actual value so the
// compare step can show Node vs Go side by side even where the attachment only
// asks that the behaviour exist. Nothing asserts Go must equal Node; a mismatch
// survives to the report instead of being averaged away.
import {
  request,
  stream,
  mockLog,
  mockReset,
  openaiStreamText,
  openaiStreamToolArgs,
  doneCount,
} from "./lib/http.mjs";

const judge = (name, expected, actual, extra = {}) => ({
  name,
  expected,
  actual,
  pass: JSON.stringify(expected) === JSON.stringify(actual),
  ...extra,
});

const observe = (name, actual, extra = {}) => ({ name, expected: null, actual, pass: true, kind: "observe", ...extra });

const sum = (checks) => (checks.every((c) => c.pass) ? "pass" : "fail");

async function adminCookie(ctx) {
  if (ctx._cookie !== undefined) return ctx._cookie;
  const res = await request(ctx.base, "/api/auth/login", { body: { password: ctx.password } });
  const setCookie = res.headers["set-cookie"] || "";
  const m = /auth_token=[^;]+/.exec(setCookie);
  ctx._cookie = m ? m[0] : null;
  ctx._loginStatus = res.status;
  return ctx._cookie;
}

// ------------------------------------------------------------------- T-001
export async function T001(ctx) {
  const checks = [];
  await mockReset(ctx.mockBase);

  const models = await request(ctx.base, "/v1/models", { method: "GET", key: ctx.key });
  checks.push(judge("models status", 200, models.status));
  checks.push(judge("models content-type is JSON", true, /application\/json/.test(models.contentType)));
  const modelIds = (models.json?.data || []).map((m) => m.id);
  checks.push(judge("models payload is a non-empty list", true, modelIds.length > 0));

  const noKey = await request(ctx.base, "/v1/models", { method: "GET" });
  checks.push(observe("models without a key", noKey.status));

  const chat = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mock/echo", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("chat completions status", 200, chat.status));
  checks.push(judge("chat returns application/json", true, /application\/json/.test(chat.contentType)));
  checks.push(judge("chat content", "pong", chat.json?.choices?.[0]?.message?.content));
  checks.push(judge("chat usage has total_tokens", true, typeof chat.json?.usage?.total_tokens === "number"));

  const messages = await request(ctx.base, "/v1/messages", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mockclaude/echo", max_tokens: 64, messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("messages status", 200, messages.status));
  checks.push(judge("messages is an Anthropic message", "message", messages.json?.type));
  checks.push(judge("messages content text", "pong", messages.json?.content?.[0]?.text));

  const count = await request(ctx.base, "/v1/messages/count_tokens", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mockclaude/echo", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("count_tokens status", 200, count.status));
  checks.push(judge("count_tokens returns input_tokens", true, typeof count.json?.input_tokens === "number"));

  const responses = await request(ctx.base, "/v1/responses", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mock/echo", input: "hi" },
  });
  checks.push(judge("responses status", 200, responses.status));
  checks.push(judge("responses object", "response", responses.json?.object));
  const respText =
    responses.json?.output_text ??
    responses.json?.output?.[0]?.content?.[0]?.text;
  checks.push(judge("responses carries the text", "pong", respText));

  await mockReset(ctx.mockBase);
  const unknownRoutes = [
    ["chat", "/v1/chat/completions", { messages: [{ role: "user", content: "hi" }] }],
    ["Messages", "/v1/messages", { messages: [{ role: "user", content: "hi" }], max_tokens: 16 }],
    ["Responses", "/v1/responses", { input: "hi" }],
    ["embeddings", "/v1/embeddings", { input: "hi" }],
  ];
  for (const [label, path, payload] of unknownRoutes) {
    for (const [model, provider] of [["nope/not-a-model", "nope"], ["parity-broken-alias", "nope"], ["unregistered-parity-id", "openai"]]) {
      const result = await request(ctx.base, path, { key: ctx.key, body: { model, ...payload } });
      const embedding = label === "embeddings";
      checks.push(judge(`${label} rejects ${model} with the Node envelope`, [
        embedding ? 400 : 404, "invalid_request_error", embedding ? "bad_request" : "model_not_found",
        `No ${embedding ? "" : "active "}credentials for provider: ${provider}`,
      ], [result.status, result.json?.error?.type, result.json?.error?.code, result.json?.error?.message]));
    }
  }
  checks.push(judge("unresolved model calls never reach the upstream", 0, (await mockLog(ctx.mockBase)).length));

  for (const model of ["parity-echo-alias", "mock/vendor/model:preview", ctx.manifest.ids.OPENAI_NODE + "/echo"]) {
    const result = await request(ctx.base, "/v1/chat/completions", {
      key: ctx.key,
      headers: { accept: "application/json" },
      body: { model, messages: [{ role: "user", content: "hi" }] },
    });
    checks.push(judge(`configured model route ${model} responds`, 200, result.status));
  }

  const rootChat = await request(ctx.base, "/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mock/echo", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(observe("root /chat/completions status", rootChat.status));

  const apiV1Chat = await request(ctx.base, "/api/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mock/echo", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(observe("/api/v1/chat/completions status", apiV1Chat.status));

  return { id: "T-001", title: "Routes, JSON contract, models/count_tokens", checks, result: sum(checks) };
}

// ------------------------------------------------------------------- T-002
export async function T002(ctx) {
  const checks = [];
  await mockReset(ctx.mockBase);

  const tool = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: {
      model: "mock/tool",
      messages: [{ role: "user", content: "read a.txt" }],
      tools: [
        {
          type: "function",
          function: {
            name: "read_file",
            description: "read a file",
            parameters: { type: "object", properties: { path: { type: "string" } }, required: ["path"] },
          },
        },
      ],
    },
  });
  const call = tool.json?.choices?.[0]?.message?.tool_calls?.[0];
  checks.push(judge("tool call finish_reason", "tool_calls", tool.json?.choices?.[0]?.finish_reason));
  checks.push(judge("tool call keeps id", true, typeof call?.id === "string" && call.id.length > 0));
  let parsedArgs = null;
  try {
    parsedArgs = JSON.parse(call?.function?.arguments || "");
  } catch {
    parsedArgs = "unparseable";
  }
  checks.push(judge("tool call arguments parse", { path: "a.txt" }, parsedArgs));

  const toolStream = await stream(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    body: { model: "mock/tool", stream: true, messages: [{ role: "user", content: "read a.txt" }] },
  });
  const streamedArgs = openaiStreamToolArgs(toolStream.events);
  checks.push(judge("streamed tool call has deltas", true, streamedArgs.length > 0));
  let parsedStreamed = null;
  try {
    parsedStreamed = JSON.parse(streamedArgs || "{}");
  } catch {
    parsedStreamed = "unparseable";
  }
  checks.push(judge("streamed tool arguments parse", { path: "a.txt" }, parsedStreamed));

  const emptyTool = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: {
      model: "mock/tool-empty",
      messages: [{ role: "user", content: "read a.txt" }],
      tools: [{ type: "function", function: { name: "read_file", parameters: { type: "object", properties: {} } } }],
    },
  });
  const emptyCall = emptyTool.json?.choices?.[0]?.message?.tool_calls?.[0];
  checks.push(judge("empty-args tool call status", 200, emptyTool.status));
  checks.push(judge("empty-args tool call finishes", "tool_calls", emptyTool.json?.choices?.[0]?.finish_reason));
  checks.push(judge("empty arguments stay a string", "", emptyCall?.function?.arguments ?? ""));

  const textStream = await stream(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    body: { model: "mock/stream", stream: true, messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("stream text", "pong", openaiStreamText(textStream.events)));
  checks.push(judge("stream ends with one [DONE]", 1, doneCount(textStream.events)));
  checks.push(judge("stream last event is [DONE]", "[DONE]", textStream.events.at(-1)?.data?.trim()));
  const finishIdx = textStream.events.findIndex((e) => e.json?.choices?.some((c) => c.finish_reason === "stop"));
  checks.push(judge("finish_reason precedes [DONE]", true, finishIdx !== -1 && finishIdx < textStream.events.length - 1));
  const usageChunk = textStream.events.find((e) => e.json?.usage);
  checks.push(observe("stream usage chunk present", Boolean(usageChunk?.json?.usage?.total_tokens)));

  const multiTurn = await request(ctx.base, "/v1/messages", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: {
      model: "mockclaude/echo",
      max_tokens: 64,
      messages: [
        { role: "user", content: "read a.txt" },
        {
          role: "assistant",
          content: [
            { type: "text", text: "working" },
            { type: "tool_use", id: "toolu_mock_1", name: "read_file", input: { path: "a.txt" } },
          ],
        },
        {
          role: "user",
          content: [
            { type: "tool_result", tool_use_id: "toolu_mock_1", content: [{ type: "text", text: "file body" }] },
            { type: "text", text: "summarise" },
          ],
        },
      ],
    },
  });
  checks.push(judge("multi-turn tool_result status", 200, multiTurn.status));
  checks.push(judge("multi-turn tool_result reply", "pong", multiTurn.json?.content?.find((c) => c.type === "text")?.text));

  const schemaBody = {
    model: "mock/schema",
    messages: [{ role: "user", content: "emit json" }],
    response_format: {
      type: "json_schema",
      json_schema: {
        name: "parity_schema",
        strict: true,
        schema: {
          type: "object",
          properties: {
            required: { type: "array", items: { type: "string" } },
            properties: { type: "object", properties: { items: { type: "boolean" } }, required: ["items"] },
            items: { type: "array", items: { type: "integer" } },
          },
          required: ["required", "properties", "items"],
        },
      },
    },
  };
  const schema = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: schemaBody,
  });
  checks.push(judge("keyword-name schema status", 200, schema.status));
  const log = await mockLog(ctx.mockBase);
  const schemaCall = log.filter((c) => c.behavior === "schema").at(-1);
  const forwarded = JSON.stringify(schemaCall?.shape?.body ?? {});
  // Node rewrites json_schema into a system prompt + json_object; Go may forward
  // the schema verbatim. Either is fine — what must survive is every property
  // name, including those that collide with schema keywords (B-004).
  const preserved = ["required", "items", "properties"].every((k) => forwarded.includes(k));
  checks.push(
    judge("schema property names survive the hop", true, preserved, {
      note: "checked against the request the mock upstream actually received",
    }),
  );

  return { id: "T-002", title: "JSON/SSE/tool-call contract", checks, result: sum(checks) };
}

// ------------------------------------------------------------------- T-003
export async function T003(ctx) {
  const checks = [];

  await mockReset(ctx.mockBase);
  const ok = await stream(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    body: { model: "mock/stream", stream: true, messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("successful SSE has exactly one [DONE]", 1, doneCount(ok.events)));
  checks.push(judge("successful SSE ends with [DONE]", "[DONE]", ok.events.at(-1)?.data?.trim()));

  await mockReset(ctx.mockBase);
  const midFail = await stream(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    body: { model: "mock/fail-mid", stream: true, messages: [{ role: "user", content: "hi" }] },
  });
  const sawError = midFail.events.some((e) => e.json?.error);
  checks.push(judge("mid-stream failure carries an error frame", true, sawError));
  checks.push(
    judge(
      "mid-stream failure does not report a clean finish",
      true,
      !midFail.events.some((e) => e.json?.choices?.some((c) => c.finish_reason === "stop")),
    ),
  );
  checks.push(judge("mid-stream failure ends with one [DONE]", 1, doneCount(midFail.events)));

  const html = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mock/bad-json", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("HTML upstream body is rejected, not passed off as success", true, html.status >= 400));
  checks.push(judge("HTML rejection is a JSON error", true, Boolean(html.json?.error)));

  // Both stacks park connections briefly after a 502; let that expire so the
  // cancellation test measures cancellation, not the previous case's cooldown.
  await new Promise((r) => setTimeout(r, 2500));
  await mockReset(ctx.mockBase);
  const cancelled = await stream(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    body: { model: "mock/slow", stream: true, messages: [{ role: "user", content: "hi" }] },
    abortAfterMs: 500,
  });
  await new Promise((r) => setTimeout(r, 3000));
  const log = await mockLog(ctx.mockBase);
  const slow = log.filter((c) => c.behavior === "slow" && !c.event);
  const ended = log.filter((c) => c.event === "slow_stream_ended" && c.behavior === "slow");
  const lastEnd = ended.at(-1);
  const released = Boolean(lastEnd && lastEnd.tokensSent < 40);
  checks.push(judge("cancel: upstream request was opened", true, slow.length >= 1));
  checks.push(judge("cancel: client abort ended the local stream", true, cancelled.aborted === true));
  checks.push(
    judge("cancel: upstream stream is released", true, released, {
      note: lastEnd
        ? `mock sent ${lastEnd.tokensSent}/40 tokens in ${lastEnd.elapsedMs} ms — ${released ? "client close propagated" : "mock ran to completion, so the abort never reached it"}`
        : "no slow-stream record at the mock",
    }),
  );


  return { id: "T-003", title: "Stream success/failure/cancel + HTML body", checks, result: sum(checks.filter((c) => c.kind !== "not-run")) };
}

// ------------------------------------------------------------------- T-004
// One combo probe per gateway process. Every fallback probe below starts on
// `mock/overload`, whose 429 parks that provider for the rest of the process;
// running two of them back to back made the second read a stale state and
// report "0 upstream calls". run-all.sh restarts the gateway per case, so the
// split is what keeps each sub-case honest.
export async function T004(ctx) {
  const checks = [];
  const chatCalls = (log) => log.filter((c) => !c.event && c.path.endsWith("/chat/completions"));

  await mockReset(ctx.mockBase);
  const mid = await stream(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    body: { model: "combo-midfail", stream: true, messages: [{ role: "user", content: "hi" }] },
  });
  const midCalls = chatCalls(await mockLog(ctx.mockBase));
  // Node pins this at one upstream call: once a token is on the wire, a failed
  // turn ends there instead of replaying the same prompt on another account.
  checks.push(judge("post-token failure does not fall back to the next model", 1, midCalls.length));
  checks.push(judge("post-token failure does not splice two answers", false, openaiStreamText(mid.events).includes("pong")));
  checks.push(judge("post-token failure preserves the first model output", "par", openaiStreamText(mid.events)));
  checks.push(judge("post-token failure emits one error frame", 1, mid.events.filter((e) => e.json?.error).length));
  checks.push(judge("post-token socket loss uses the gateway timeout code", "gateway_timeout",
    mid.events.find((e) => e.json?.error)?.json.error.code));
  checks.push(judge("post-token failure emits one [DONE]", 1, doneCount(mid.events)));
  checks.push(judge("post-token failure ends with [DONE]", "[DONE]", mid.events.at(-1)?.data?.trim()));

  return { id: "T-004", title: "Post-token failure must not fail over", checks, result: sum(checks) };
}

// ------------------------------------------------------------------ T-004b
export async function T004b(ctx) {
  const checks = [];
  const chatCalls = (log) => log.filter((c) => !c.event && c.path.endsWith("/chat/completions"));

  await mockReset(ctx.mockBase);
  const before = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "combo-fallback", messages: [{ role: "user", content: "hi" }] },
  });
  const attempts = chatCalls(await mockLog(ctx.mockBase));
  checks.push(judge("combo fallback returns the second model", "pong", before.json?.choices?.[0]?.message?.content));
  checks.push(judge("combo fallback tries the overloaded model first", "overload", attempts[0]?.behavior));
  checks.push(judge("combo fallback ends on the healthy model", "echo", attempts.at(-1)?.behavior));
  checks.push(judge("model 429 uses both configured accounts then one eligible account", ["overload", "overload", "echo"], attempts.map((call) => call.behavior)));
  checks.push(
    observe("combo fallback upstream call count", attempts.length, {
      note: "two accounts on the first member cost two calls before the second model is tried",
    }),
  );

  return { id: "T-004b", title: "Combo fallback within one provider", checks, result: sum(checks) };
}

// ------------------------------------------------------------------ T-004g
export async function T004g(ctx) {
  const checks = [];
  const send = (model) => request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model, messages: [{ role: "user", content: "hi" }] },
  });
  const calls = async () => (await mockLog(ctx.mockBase)).filter((c) => !c.event && c.path.endsWith("/chat/completions"));
  const go = ctx.target === "go";

  const scoped = await send("combo-request-throttle");
  checks.push(judge("request throttle falls through to the next member", "pong", scoped.json?.choices?.[0]?.message?.content));
  checks.push(judge("request throttle attempt order", go ? ["request-throttle", "echo"] : ["request-throttle", "request-throttle", "echo"],
    (await calls()).map((c) => c.behavior)));
  await mockReset(ctx.mockBase);

  const ambiguous = await send("combo-ambiguous-throttle");
  const ambiguityResult = (await calls()).map((c) => c.behavior);
  checks.push(judge("unclassified throttle follows the documented stack policy", go ? ["ambiguous-throttle", "ambiguous-throttle"] :
    ["ambiguous-throttle", "ambiguous-throttle", "echo"], ambiguityResult));
  checks.push(judge("unclassified throttle result follows the stack policy", !go, ambiguous.status === 200));
  await mockReset(ctx.mockBase);

  return { id: "T-004g", title: "Request and ambiguous throttles", checks, result: sum(checks) };
}

export async function T004h(ctx) {
  const checks = [];
  const send = (model) => request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model, messages: [{ role: "user", content: "hi" }] },
  });
  const go = ctx.target === "go";
  const calls = async () => (await mockLog(ctx.mockBase)).filter((c) => !c.event && c.path.endsWith("/chat/completions"));
  const quota = await send("combo-account-quota");
  const first = await calls();
  checks.push(judge("account quota walks only eligible configured accounts", go ? ["account-quota", "account-quota"] :
    ["account-quota", "account-quota", "echo"], first.map((c) => c.behavior)));
  checks.push(judge("the throttled leg uses only the two fixture accounts", ["sk-mock-upstream-a", "sk-mock-upstream-b"],
    first.filter((c) => c.behavior === "account-quota").map((c) => c.auth).sort()));
  checks.push(judge("explicit quota follows the documented stack policy", !go, quota.status === 200));
  const sibling = await send("mock/echo");
  checks.push(judge("account quota keeps the sibling from opening a cooled credential", !go, sibling.status === 200));
  await send("mock/account-quota");
  checks.push(judge("same-model cooldown prevents another 429 call", 2, (await calls()).filter((c) => c.behavior === "account-quota").length));
  if (go) {
    const retry = Number(quota.headers["retry-after"]);
    checks.push(judge("Go preserves Retry-After on terminal account quota", true, retry > 0 && retry <= 15));
  } else {
    checks.push(observe("Go preserves Retry-After on terminal account quota", null, { note: "Node succeeded through its model lock policy" }));
  }
  return { id: "T-004h", title: "Explicit account quota and Retry-After", checks, result: sum(checks) };
}

// ------------------------------------------------------------------ T-004c
export async function T004c(ctx) {
  const checks = [];

  await mockReset(ctx.mockBase);
  const cross = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "combo-cross", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("cross-provider combo fallback succeeds", "pong", cross.json?.choices?.[0]?.message?.content));

  return { id: "T-004c", title: "Combo fallback across providers", checks, result: sum(checks) };
}

// ------------------------------------------------------------------ T-004d
export async function T004d(ctx) {
  const checks = [];

  await mockReset(ctx.mockBase);
  const streamed = await stream(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    body: { model: "combo-fallback", stream: true, messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("streamed combo fallback text", "pong", openaiStreamText(streamed.events)));
  checks.push(judge("streamed combo fallback answers once", 1, doneCount(streamed.events)));

  return { id: "T-004d", title: "Streamed combo fallback", checks, result: sum(checks) };
}

// ------------------------------------------------------------------ T-004e
// Exhaustion and cooldown live in their own case so the gateway starts clean.
export async function T004e(ctx) {
  const checks = [];
  const chatCalls = (log) => log.filter((c) => !c.event && c.path.endsWith("/chat/completions"));

  await mockReset(ctx.mockBase);
  const exhausted = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mock/overload", messages: [{ role: "user", content: "hi" }] },
  });
  const exhaustedCalls = chatCalls(await mockLog(ctx.mockBase));
  checks.push(judge("all-accounts-exhausted reports an error", true, Boolean(exhausted.json?.error)));
  checks.push(observe("all-accounts-exhausted status", exhausted.status));
  checks.push(
    observe("all-accounts-exhausted upstream calls", exhaustedCalls.length, {
      note: "one call per configured account before the gateway gives up",
    }),
  );

  const cooled = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mock/overload", messages: [{ role: "user", content: "hi" }] },
  });
  const cooldownCalls = chatCalls(await mockLog(ctx.mockBase));
  checks.push(observe("cooldown retry status", cooled.status));
  checks.push(
    observe("cooldown retry upstream calls (cumulative)", cooldownCalls.length, {
      note: "unchanged means the cooldown kept the gateway from re-hitting the accounts",
    }),
  );

  return { id: "T-004e", title: "All-accounts-exhausted and cooldown", checks, result: sum(checks) };
}

// ------------------------------------------------------------------ T-004f
export async function T004f(ctx) {
  await mockReset(ctx.mockBase);
  const reply = await stream(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    body: { model: "combo-precommit", stream: true, messages: [{ role: "user", content: "hi" }] },
  });
  const calls = (await mockLog(ctx.mockBase)).filter((c) => !c.event);
  const checks = [
    judge("503 before commit reaches the spare model", "echo", calls.at(-1)?.model),
    judge("only the spare model produces output", "pong", openaiStreamText(reply.events)),
    judge("pre-commit fallback does not duplicate [DONE]", true, doneCount(reply.events) <= 1),
    observe("pre-commit cross-protocol fallback [DONE] count", doneCount(reply.events)),
  ];
  return { id: "T-004f", title: "Stream fallback after pre-commit 503", checks, result: sum(checks) };
}

// ------------------------------------------------------------------- T-005
export async function T005(ctx) {
  const checks = [];

  const valid = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.key,
    headers: { accept: "application/json" },
    body: { model: "mock/echo", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("valid key is served", 200, valid.status));

  const invalid = await request(ctx.base, "/v1/chat/completions", {
    key: "sk-parity-invalid",
    headers: { accept: "application/json" },
    body: { model: "mock/echo", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("invalid key is 401", 401, invalid.status));

  const missing = await request(ctx.base, "/v1/chat/completions", {
    headers: { accept: "application/json" },
    body: { model: "mock/echo", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("missing key is 401", 401, missing.status));

  const allowedCombo = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.restrictedKey,
    headers: { accept: "application/json" },
    body: { model: "combo-mock", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("restricted key may call its allowed combo", 200, allowedCombo.status));

  const deniedModel = await request(ctx.base, "/v1/chat/completions", {
    key: ctx.restrictedKey,
    headers: { accept: "application/json" },
    body: { model: "mock/echo", messages: [{ role: "user", content: "hi" }] },
  });
  checks.push(judge("restricted key is denied a model outside its allow list", 403, deniedModel.status));

  const adminByClientKey = await request(ctx.base, "/api/providers", { method: "GET", key: ctx.key });
  checks.push(judge("client key cannot read the admin API", 401, adminByClientKey.status));

  const settingsByClientKey = await request(ctx.base, "/api/settings", { method: "GET", key: ctx.key });
  checks.push(judge("client key cannot read dashboard settings", 401, settingsByClientKey.status));

  // The malformed payload is deliberately unusable even if the gate regresses.
  const deniedWrite = await request(ctx.base, "/api/keys", {
    method: "POST",
    key: ctx.key,
    body: { name: "", tokenQuota: {} },
  });
  checks.push(judge("client key is denied before admin write validation", 401, deniedWrite.status));

  const cookie = await adminCookie(ctx);
  checks.push(judge("dashboard login succeeds", 200, ctx._loginStatus));
  const adminBySession = await request(ctx.base, "/api/providers", {
    method: "GET",
    headers: cookie ? { cookie } : {},
  });
  checks.push(judge("dashboard session can read the admin API", 200, adminBySession.status));

  const secrets = [ctx.key, ctx.restrictedKey, "sk-mock-upstream-a", "sk-mock-upstream-b", "sk-mock-upstream-c"];
  const hits = secrets.filter((s) => (adminBySession.text || "").includes(s));
  checks.push(judge("admin API response contains no client or upstream secret", [], hits));

  const echoHits = [ctx.key, "sk-mock-upstream-a"].filter((s) => (invalid.text + missing.text).includes(s));
  checks.push(judge("error bodies echo no secret", [], echoHits));

  return { id: "T-005", title: "API keys, admin boundary, secret hygiene", checks, result: sum(checks) };
}

// Native Ollama is outside the P0 client set. These observations describe
// the wire contract without counting it as parity.
export async function T007(ctx) {
  const checks = [];
  for (const path of ["/v1/chat/completions", "/v1/api/chat", "/api/v1/api/chat"]) {
    await mockReset(ctx.mockBase);
    const response = await request(ctx.base, path, {
      key: ctx.key,
      body: { model: "ollama-local/p0-ollama", messages: [{ role: "user", content: "hi" }], stream: true },
    });
    const text = response.text;
    const lines = text.split("\n");
    const upstreamPaths = (await mockLog(ctx.mockBase)).filter((entry) => !entry.event).map((entry) => entry.path);
    checks.push(observe(path + " status", response.status));
    checks.push(observe(path + " content type", response.contentType.split(";")[0]));
    checks.push(observe(path + " upstream route (native or compatible)", upstreamPaths.join(", ")));
    checks.push(observe(path + " contains fixture content", text.includes("ollama-loopback")));
    checks.push(observe(path + " NDJSON terminal frames", lines.filter((line) => line.startsWith("{") && line.includes('"done":true')).length));
    checks.push(observe(path + " SSE terminal frames", lines.filter((line) => line.trim() === "data: [DONE]").length));
    checks.push(observe(path + " maps native input usage to OpenAI usage", /"prompt_tokens":\s*2\b/.test(text)));
  }
  return { id: "T-007", title: "Ollama native and OpenAI-compatible wire (outside the P0 client set)", checks, result: "observe" };
}

export const CASES = {
  "T-001": T001,
  "T-002": T002,
  "T-003": T003,
  "T-004": T004,
  "T-004b": T004b,
  "T-004c": T004c,
  "T-004d": T004d,
  "T-004e": T004e,
  "T-004f": T004f,
  "T-004g": T004g,
  "T-004h": T004h,
  "T-005": T005,
  "T-007": T007,
};
