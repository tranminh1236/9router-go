// Small HTTP/SSE helpers shared by the parity cases.
export async function request(base, path, { method = "POST", key, headers = {}, body, timeoutMs = 20000 } = {}) {
  const h = { ...headers };
  if (body !== undefined) h["content-type"] = "application/json";
  if (key) h.authorization = `Bearer ${key}`;
  const ac = new AbortController();
  const timer = setTimeout(() => ac.abort(), timeoutMs);
  const startedAt = Date.now();
  try {
    const res = await fetch(`${base}${path}`, {
      method,
      headers: h,
      body: body === undefined ? undefined : JSON.stringify(body),
      signal: ac.signal,
    });
    const text = await res.text();
    let json;
    try {
      json = JSON.parse(text);
    } catch {
      json = undefined;
    }
    return {
      status: res.status,
      headers: Object.fromEntries(res.headers),
      contentType: res.headers.get("content-type") || "",
      text,
      json,
      ms: Date.now() - startedAt,
    };
  } finally {
    clearTimeout(timer);
  }
}

// Read an SSE response to completion, returning parsed events plus the raw
// text. Accepts an AbortController so the cancellation case can hang up.
export async function stream(base, path, { key, headers = {}, body, abortAfterMs } = {}) {
  const h = { "content-type": "application/json", accept: "text/event-stream", ...headers };
  if (key) h.authorization = `Bearer ${key}`;
  const ac = new AbortController();
  const startedAt = Date.now();
  let aborted = false;
  if (abortAfterMs) {
    setTimeout(() => {
      aborted = true;
      ac.abort();
    }, abortAfterMs);
  }
  let res;
  try {
    res = await fetch(`${base}${path}`, {
      method: "POST",
      headers: h,
      body: JSON.stringify(body),
      signal: ac.signal,
    });
  } catch (err) {
    return { aborted, error: String(err), events: [], raw: "", status: 0, ms: Date.now() - startedAt };
  }
  const status = res.status;
  const contentType = res.headers.get("content-type") || "";
  let raw = "";
  const events = [];
  try {
    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = "";
    while (true) {
      const { value, done } = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, { stream: true });
      let idx;
      while ((idx = buffer.indexOf("\n\n")) !== -1) {
        const block = buffer.slice(0, idx);
        buffer = buffer.slice(idx + 2);
        pushEvent(block, events);
      }
    }
    if (buffer.trim()) pushEvent(buffer, events);
  } catch (err) {
    raw += `\n/* stream error: ${err?.name === "AbortError" ? "aborted" : String(err)} */`;
  }
  raw = events.map((e) => (e.event ? `event: ${e.event}\ndata: ${e.data}` : `data: ${e.data}`)).join("\n\n");
  return { status, contentType, events, raw, aborted, ms: Date.now() - startedAt, bodyClosed: true };
}

function pushEvent(block, events) {
  let event = null;
  const data = [];
  for (const line of block.split("\n")) {
    if (line.startsWith("event:")) event = line.slice(6).trim();
    else if (line.startsWith("data:")) data.push(line.slice(5).trimStart());
  }
  if (!event && data.length === 0) return;
  const raw = data.join("\n");
  let json;
  try {
    json = JSON.parse(raw);
  } catch {
    json = undefined;
  }
  events.push({ event, data: raw, json });
}

// Concatenated text of an OpenAI chat stream.
export function openaiStreamText(events) {
  return events
    .filter((e) => e.json?.choices)
    .flatMap((e) => e.json.choices)
    .map((c) => c.delta?.content || "")
    .join("");
}

export function openaiStreamToolArgs(events) {
  return events
    .filter((e) => e.json?.choices)
    .flatMap((e) => e.json.choices)
    .flatMap((c) => c.delta?.tool_calls || [])
    .map((t) => t.function?.arguments || "")
    .join("");
}

export function doneCount(events) {
  return events.filter((e) => e.data.trim() === "[DONE]").length;
}

export async function mockLog(mockBase) {
  const res = await fetch(`${mockBase}/_ctl/log`);
  return (await res.json()).calls;
}

export async function mockReset(mockBase) {
  await fetch(`${mockBase}/_ctl/reset`, { method: "POST" });
}
