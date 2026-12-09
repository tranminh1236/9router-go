#!/usr/bin/env node
// Deterministic mock upstream for Node<->Go parity runs.
//
// Listens on MOCK_PORT (default 20999). Every route the two gateways can be
// pointed at is served here: OpenAI chat completions (JSON + SSE), Anthropic
// messages (+ count_tokens), OpenAI responses, and a model list. Behaviour is
// selected by the requested model id so a fixture row never has to change
// between cases:
//
//   echo        normal JSON / SSE text answer
//   stream      SSE text answer (same as echo, but forces the streaming path)
//   tool        tool_calls answer with parseable JSON arguments
//   tool-empty  tool_call whose arguments string is "" (B-005)
//   schema      echoes the response_format json_schema payload back so the
//               harness can verify `required`/`items`/`properties` survive
//   overload    429 upstream_overloaded (fallback-before-first-byte)
//   unavailable 503 before sending a stream
//   fail-mid    SSE: two deltas, then an error event and an abrupt close
//   slow        SSE dripping one token every 150 ms (cancellation case)
//   bad-json    200 text/html body where JSON is expected
//
// Control surface (never reached by the gateways):
//   POST /_ctl/reset          clear the call log
//   GET  /_ctl/log            dump the call log (JSON)
//   GET  /_ctl/health         liveness
//
// No outbound network, no credentials: the only secret in the whole run is the
// literal string "sk-mock-upstream" the fixture stores.
import http from "node:http";

const PORT = Number(process.env.MOCK_PORT || 20999);
const log = [];
let seq = 0;

function fixtureCredentialLabel(value) {
  const key = String(value).replace(/^Bearer\s+/i, "");
  return /^sk-mock-upstream-[abc]$/.test(key) ? key : key ? "<unexpected credential>" : "";
}

function record(entry) {
  log.push({ seq: ++seq, ts: new Date().toISOString(), ...entry });
}

function sendJson(res, status, body, headers = {}) {
  const text = typeof body === "string" ? body : JSON.stringify(body);
  res.writeHead(status, { "content-type": "application/json", ...headers });
  res.end(text);
}

function sse(res) {
  res.writeHead(200, {
    "content-type": "text/event-stream",
    "cache-control": "no-cache",
    connection: "keep-alive",
  });
  return (event, data, id) => {
    if (id) res.write(`id: ${id}\n`);
    if (event) res.write(`event: ${event}\n`);
    res.write(`data: ${typeof data === "string" ? data : JSON.stringify(data)}\n\n`);
  };
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

function readBody(req) {
  return new Promise((resolve) => {
    const chunks = [];
    req.on("data", (c) => chunks.push(c));
    req.on("end", () => {
      const raw = Buffer.concat(chunks).toString("utf8");
      try {
        resolve(raw ? JSON.parse(raw) : {});
      } catch {
        resolve({ __raw: raw });
      }
    });
  });
}

function behaviorOf(model = "") {
  const tail = String(model).split("/").pop() || "";
  const known = ["echo", "stream", "tool", "tool-empty", "schema", "overload", "account-quota", "ambiguous-throttle", "request-throttle", "unavailable", "fail-mid", "slow", "bad-json"];
  return known.find((k) => tail === k) || "echo";
}

// ---------------------------------------------------------------- OpenAI chat
function openaiJson(model, behavior, body) {
  const base = {
    id: "chatcmpl-mock-1",
    object: "chat.completion",
    created: 1700000000,
    model,
    usage: { prompt_tokens: 11, completion_tokens: 7, total_tokens: 18 },
    system_fingerprint: "fp_mock",
  };
  if (behavior === "tool" || behavior === "tool-empty") {
    return {
      ...base,
      choices: [
        {
          index: 0,
          message: {
            role: "assistant",
            content: null,
            tool_calls: [
              {
                id: "call_mock_1",
                type: "function",
                function: {
                  name: "read_file",
                  arguments: behavior === "tool-empty" ? "" : JSON.stringify({ path: "a.txt" }),
                },
              },
            ],
          },
          finish_reason: "tool_calls",
        },
      ],
    };
  }
  if (behavior === "schema") {
    return {
      ...base,
      choices: [
        {
          index: 0,
          message: {
            role: "assistant",
            content: JSON.stringify({ echoed_format: body?.response_format || null }),
          },
          finish_reason: "stop",
        },
      ],
    };
  }
  return {
    ...base,
    choices: [{ index: 0, message: { role: "assistant", content: "pong" }, finish_reason: "stop" }],
  };
}

async function openaiStream(req, res, model, behavior, body) {
  const write = sse(res);
  const chunk = (delta, finish = null) => ({
    id: "chatcmpl-mock-1",
    object: "chat.completion.chunk",
    created: 1700000000,
    model,
    choices: [{ index: 0, delta, finish_reason: finish }],
  });

  write(null, chunk({ role: "assistant", content: "" }));

  if (behavior === "fail-mid") {
    write(null, chunk({ content: "par" }));
    await sleep(30);
    write(null, { error: { message: "mock upstream exploded mid-stream", type: "upstream_error" } });
    res.destroy(); // abrupt close: no [DONE], no finish_reason
    record({ event: "upstream_aborted", path: "/chat/completions", model });
    return;
  }

  if (behavior === "tool" || behavior === "tool-empty") {
    write(null, chunk({ tool_calls: [{ index: 0, id: "call_mock_1", type: "function", function: { name: "read_file", arguments: "" } }] }));
    await sleep(20);
    write(null, chunk({ tool_calls: [{ index: 0, function: { arguments: behavior === "tool-empty" ? "" : '{"path":"a.txt"}' } }] }));
    await sleep(20);
    write(null, chunk({}, "tool_calls"));
  } else if (behavior === "slow") {
    let sent = 0;
    const started = Date.now();
    for (let i = 0; i < 40; i++) {
      if (res.writableEnded || res.destroyed) break;
      write(null, chunk({ content: `tok${i} ` }));
      sent += 1;
      await sleep(150);
    }
    if (!res.writableEnded && !res.destroyed) {
      write(null, chunk({}, "stop"));
      write(null, "[DONE]");
      res.end();
    }
    // A cancelled client shows up as sent < 40 (the loop breaks when the
    // socket dies); a full run is 40 tokens over ~6 s.
    record({ event: "slow_stream_ended", path: "/chat/completions", model, behavior: "slow", tokensSent: sent, elapsedMs: Date.now() - started });
    return;
  } else {
    write(null, chunk({ content: "po" }));
    await sleep(20);
    write(null, chunk({ content: "ng" }));
    await sleep(20);
    write(null, chunk({}, "stop"));
  }

  if (body?.stream_options?.include_usage) {
    write(null, {
      id: "chatcmpl-mock-1",
      object: "chat.completion.chunk",
      created: 1700000000,
      model,
      choices: [],
      usage: { prompt_tokens: 11, completion_tokens: 7, total_tokens: 18 },
    });
  }
  write(null, "[DONE]");
  res.end();
}

// --------------------------------------------------------------- Anthropic
function anthropicJson(model, behavior) {
  const content =
    behavior === "tool" || behavior === "tool-empty"
      ? [
          { type: "text", text: "working" },
          {
            type: "tool_use",
            id: "toolu_mock_1",
            name: "read_file",
            input: behavior === "tool-empty" ? {} : { path: "a.txt" },
          },
        ]
      : [{ type: "text", text: "pong" }];
  return {
    id: "msg_mock_1",
    type: "message",
    role: "assistant",
    model,
    content,
    stop_reason: content.some((c) => c.type === "tool_use") ? "tool_use" : "end_turn",
    stop_sequence: null,
    usage: { input_tokens: 11, output_tokens: 7 },
  };
}

function anthropicStream(res, model, behavior) {
  const write = sse(res);
  write("message_start", {
    type: "message_start",
    message: {
      id: "msg_mock_1",
      type: "message",
      role: "assistant",
      model,
      content: [],
      stop_reason: null,
      stop_sequence: null,
      usage: { input_tokens: 11, output_tokens: 1 },
    },
  });
  let blockIndex = 0;
  write("content_block_start", { type: "content_block_start", index: blockIndex, content_block: { type: "text", text: "" } });
  write("content_block_delta", { type: "content_block_delta", index: blockIndex, delta: { type: "text_delta", text: "pong" } });
  write("content_block_stop", { type: "content_block_stop", index: blockIndex });
  if (behavior === "tool" || behavior === "tool-empty") {
    blockIndex += 1;
    write("content_block_start", {
      type: "content_block_start",
      index: blockIndex,
      content_block: { type: "tool_use", id: "toolu_mock_1", name: "read_file", input: {} },
    });
    write("content_block_delta", {
      type: "content_block_delta",
      index: blockIndex,
      delta: {
        type: "input_json_delta",
        partial_json: behavior === "tool-empty" ? "" : '{"path":"a.txt"}',
      },
    });
    write("content_block_stop", { type: "content_block_stop", index: blockIndex });
  }
  write("message_delta", {
    type: "message_delta",
    delta: { stop_reason: blockIndex > 0 ? "tool_use" : "end_turn", stop_sequence: null },
    usage: { output_tokens: 7 },
  });
  write("message_stop", { type: "message_stop" });
  res.end();
}

// --------------------------------------------------------------- Responses
function responsesJson(model) {
  return {
    id: "resp_mock_1",
    object: "response",
    created_at: 1700000000,
    status: "completed",
    model,
    output: [
      {
        type: "message",
        id: "msg_mock_1",
        status: "completed",
        role: "assistant",
        content: [{ type: "output_text", text: "pong", annotations: [] }],
      },
    ],
    output_text: "pong",
    usage: { input_tokens: 11, output_tokens: 7, total_tokens: 18 },
  };
}

function responsesStream(res, model) {
  const write = sse(res);
  const response = responsesJson(model);
  write("response.created", {
    type: "response.created",
    response: { ...response, status: "in_progress", output: [] },
  });
  write("response.output_item.added", {
    type: "response.output_item.added",
    output_index: 0,
    item: { type: "message", id: "msg_mock_1", status: "in_progress", role: "assistant", content: [] },
  });
  write("response.output_text.delta", {
    type: "response.output_text.delta",
    item_id: "msg_mock_1",
    output_index: 0,
    content_index: 0,
    delta: "pong",
  });
  write("response.output_text.done", {
    type: "response.output_text.done",
    item_id: "msg_mock_1",
    output_index: 0,
    content_index: 0,
    text: "pong",
  });
  write("response.output_item.done", {
    type: "response.output_item.done",
    output_index: 0,
    item: response.output[0],
  });
  write("response.completed", { type: "response.completed", response });
  res.end();
}

// -------------------------------------------------------------------- server
const server = http.createServer(async (req, res) => {
  const url = new URL(req.url, `http://127.0.0.1:${PORT}`);
  const path = url.pathname;

  if (path === "/_ctl/health") return sendJson(res, 200, { ok: true, calls: log.length });
  if (path === "/_ctl/log") return sendJson(res, 200, { calls: log });
  if (path === "/_ctl/reset") {
    log.length = 0;
    seq = 0;
    return sendJson(res, 200, { ok: true });
  }

  const body = req.method === "POST" ? await readBody(req) : {};
  const model = body?.model || url.searchParams.get("model") || "echo";
  const behavior = behaviorOf(model);
  const auth = req.headers.authorization || req.headers["x-api-key"] || "";
  const entry = {
    method: req.method,
    path,
    model,
    behavior,
    auth: fixtureCredentialLabel(auth),
    stream: body?.stream === true,
    // Request-shape snapshot used by T-002 to prove fields survive translation.
    shape:
      behavior === "schema"
        ? { response_format: body?.response_format, tools: body?.tools, bodyKeys: Object.keys(body || {}), body }
        : body?.messages
          ? {
              roles: body.messages.map((m) => m.role),
              contentTypes: body.messages.flatMap((m) =>
                Array.isArray(m.content) ? m.content.map((c) => c.type) : ["string"],
              ),
            }
          : undefined,
  };
  record(entry);

  req.on("close", () => {
    if (!res.writableEnded) record({ event: "client_closed_before_end", path, model, behavior });
  });

  const isChat = path.endsWith("/chat/completions");
  const isMessages = path.endsWith("/messages");
  const isCount = path.endsWith("/messages/count_tokens");
  const isResponses = path.endsWith("/responses");
  const isModels = path.endsWith("/models") && req.method === "GET";

  try {
    if (behavior === "bad-json") {
      res.writeHead(200, { "content-type": "text/html" });
      return res.end("<html><body>upstream gateway error</body></html>");
    }

    if (isModels) {
      return sendJson(res, 200, {
        object: "list",
        data: ["echo", "stream", "tool", "tool-empty", "schema", "overload", "fail-mid", "slow"].map((id) => ({
          id,
          object: "model",
          owned_by: "mock",
        })),
      });
    }

    if (isCount) {
      return sendJson(res, 200, { input_tokens: 11 });
    }

    if (behavior === "unavailable") {
      return sendJson(res, 503, { error: { message: "fixture unavailable", type: "server_error" } });
    }

    if (behavior === "overload") {
      return sendJson(
        res,
        429,
        { error: { message: "mock overloaded", type: "rate_limit_error", code: "rate_limit_exceeded" } },
        { "retry-after": "1" },
      );
    }

    const throttle = {
      "account-quota": { scope: "account", code: "insufficient_quota", message: "Account quota exhausted" },
      "ambiguous-throttle": { code: "rate_limit_exceeded", message: "Too many requests" },
      "request-throttle": { scope: "request", code: "request_rate_limit_exceeded", message: "Request rate limit exceeded" },
    }[behavior];
    if (throttle) {
      return sendJson(res, 429, { error: { type: "rate_limit_error", ...throttle } }, { "retry-after": "15" });
    }

    if (model === "p0-ollama" && path === "/api/chat") {
      res.writeHead(200, { "content-type": "application/x-ndjson" });
      res.write(JSON.stringify({ model, message: { role: "assistant", content: "ollama-loopback" }, done: false }) + "\n");
      return res.end(JSON.stringify({
        model, message: { role: "assistant", content: "" }, done: true, done_reason: "stop",
        prompt_eval_count: 2, eval_count: 1,
      }) + "\n");
    }
    if (model === "p0-ollama" && isChat) {
      const event = sse(res);
      const chunk = { id: "mock-ollama", model, object: "chat.completion.chunk" };
      event(null, { ...chunk, choices: [{ index: 0, delta: { role: "assistant", content: "ollama-loopback" }, finish_reason: null }] });
      event(null, { ...chunk, choices: [{ index: 0, delta: {}, finish_reason: "stop" }] });
      event(null, "[DONE]");
      return res.end();
    }
    if (isChat) {
      if (body?.stream) return await openaiStream(req, res, model, behavior, body);
      return sendJson(res, 200, openaiJson(model, behavior, body));
    }
    if (isMessages) {
      if (body?.stream) return anthropicStream(res, model, behavior);
      return sendJson(res, 200, anthropicJson(model, behavior));
    }
    if (isResponses) {
      if (body?.stream) return responsesStream(res, model);
      return sendJson(res, 200, responsesJson(model));
    }
    return sendJson(res, 404, { error: { message: `mock has no route for ${path}`, type: "not_found" } });
  } catch (err) {
    if (!res.headersSent) sendJson(res, 500, { error: { message: String(err) } });
    else res.destroy();
  }
});

server.listen(PORT, "127.0.0.1", () => {
  console.log(`[mock-upstream] listening on http://127.0.0.1:${PORT}`);
});
