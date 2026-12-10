import { readFileSync } from "node:fs";
import { join } from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("../../open-sse/utils/proxyFetch.js", () => ({ proxyAwareFetch: vi.fn() }));
vi.mock("@/lib/usageDb.js", () => ({
  saveUsageHistory: vi.fn().mockResolvedValue(undefined),
  appendRequestLog: vi.fn().mockResolvedValue(undefined),
  trackPendingRequest: vi.fn(),
}));

import { proxyAwareFetch } from "../../open-sse/utils/proxyFetch.js";
import { getUsageForProvider } from "../../open-sse/services/usage.js";
import { clearKiroModelCache, resolveKiroModels } from "../../open-sse/services/kiroModels.js";
import { createPassthroughStreamWithLogger, createSSETransformStreamWithLogger } from "../../open-sse/utils/stream.js";
import { FORMATS } from "../../open-sse/translator/formats.js";
import "../translator/registerAll.js";

const fixture = (name) => readFileSync(join(process.env.PROVIDER_FIXTURES, name), "utf8");
const target = process.env.NODE_TARGET_TAG === "v0.5.131";
const response = (body, status) => new Response(JSON.stringify(body), {
  status, headers: { "Content-Type": "application/json" },
});
const upstreamEvents = (data) => data.split("\n")
  .filter((line) => line.startsWith("data: ") && line !== "data: [DONE]")
  .map((line) => JSON.parse(line.slice(6)));
const sse = (data, transform) => new Response(data).body.pipeThrough(transform);

afterEach(() => {
  vi.restoreAllMocks();
  proxyAwareFetch.mockReset();
  clearKiroModelCache();
});

describe("OpenCode Go shared provider usage", () => {
  for (const row of JSON.parse(fixture("opencode-go-usage.json"))) {
    it(row.name, async () => {
      proxyAwareFetch.mockResolvedValueOnce(response(row.body, row.status));
      expect(await getUsageForProvider({ provider: "opencode-go", apiKey: row.key })).toEqual(row.expected);
      const key = row.key.trim();
      if (key) {
        expect(proxyAwareFetch).toHaveBeenCalledExactlyOnceWith(
          "https://opencode.ai/inference/go/v1/usage",
          { method: "GET", headers: { Authorization: `Bearer ${key}`, Accept: "application/json" } }, null,
        );
      } else {
        expect(proxyAwareFetch).not.toHaveBeenCalled();
      }
    });
  }
});

describe("OpenDesign shared SSE", () => {
  const chat = fixture("opendesign-chat.sse");
  const native = fixture("opendesign-responses.sse");
  it("chat aliases and usage", async () => {
    let usage;
    const transform = createPassthroughStreamWithLogger("opendesign-go", null, "deepseek-v4.1-flash", null, null, (_, u) => { usage = u; });
    const out = await new Response(sse(chat, transform)).text();
    const deltas = upstreamEvents(out).flatMap((event) => event.choices || []).map((choice) => choice.delta);
    expect(deltas[0].reasoning).toBe("thinking one");
    expect(deltas[0].reasoning_content).toBe(target ? "thinking one" : undefined);
    expect(deltas[1].reasoning_content).toBe(" thinking two");
    expect(deltas[2].content).toBe("synthetic answer");
    // Node's Chat passthrough estimates at finish_reason before the separate
    // usage-only trailer. Go preserves the upstream trailer's exact counts.
    expect(usage).toMatchObject({ prompt_tokens: 2000, completion_tokens: target ? 10 : 7 });
  });
  it("chat-to-Responses reasoning and usage", async () => {
    const transform = createSSETransformStreamWithLogger(FORMATS.OPENAI, FORMATS.OPENAI_RESPONSES, "opendesign-go");
    const out = await new Response(sse(chat, transform)).text();
    const events = upstreamEvents(out);
    expect(events.filter((event) => event.type === "response.reasoning_summary_text.delta").map((event) => event.delta))
      .toEqual(["thinking one", " thinking two"]);
    expect(events.find((event) => event.type === "response.completed")?.response.usage)
      .toMatchObject({ input_tokens: 19, output_tokens: 7, total_tokens: 26 });
  });
  it("native Responses events and usage", async () => {
    const transform = createPassthroughStreamWithLogger("opendesign-go", null, "deepseek-v4-pro");
    const out = await new Response(sse(native, transform)).text();
    expect(upstreamEvents(out)).toEqual(upstreamEvents(native));
  });
});

describe("Kiro shared catalog", () => {
  const { response: body, cases } = JSON.parse(fixture("kiro-catalog.json"));
  for (const row of cases) {
    it(row.name, async () => {
      const creds = structuredClone(row.credentials);
      // The Node resolver takes a canonical accessToken argument. Go also
      // exercises choosing the persisted apiKey when the mirrored token is stale.
      if (creds.apiKey) creds.accessToken = creds.apiKey;
      const fetchMock = vi.spyOn(globalThis, "fetch").mockResolvedValue(response(body, row.status));
      const got = await resolveKiroModels(creds, { forceRefresh: true });
      if (row.status === 200) {
        expect(got?.rawModels).toEqual(body.models);
      } else {
        expect(got).toBeNull();
      }
      expect(fetchMock).toHaveBeenCalledTimes(1);
      const [rawURL, init] = fetchMock.mock.calls[0];
      const url = new URL(rawURL);
      const profile = target ? row.profileArn : (creds.providerSpecificData.profileArn || "");
      expect(url.hostname).toBe("q.us-east-1.amazonaws.com");
      expect(url.pathname).toBe("/ListAvailableModels");
      expect(url.searchParams.get("origin")).toBe("AI_EDITOR");
      expect(url.searchParams.get("profileArn")).toBe(profile || null);
      expect(init.method).toBe("GET");
      expect(init.headers.Authorization).toBe(`Bearer ${row.bearer}`);
      expect(init.headers.TokenType).toBe(target ? row.tokenType || undefined : undefined);
    });
  }
});
