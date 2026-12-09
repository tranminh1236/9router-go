#!/usr/bin/env node
// Build the synthetic SQLite fixture both gateways are tested against.
//
// The DDL is imported from the Node checkout's own schema module
// (src/lib/db/schema.js at the pinned SHA), so the fixture cannot silently
// drift from the schema the Node build actually expects. Every secret here is
// the literal "sk-mock-*"; nothing is copied from a live installation.
//
//   node build-db.mjs --out <path.sqlite> [--mock-base http://127.0.0.1:20999/v1]
import { execFileSync } from "node:child_process";
import { DatabaseSync } from "node:sqlite";
import { mkdirSync, writeFileSync, rmSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { pathToFileURL, fileURLToPath } from "node:url";


const here = dirname(fileURLToPath(import.meta.url));
const args = process.argv.slice(2);
const opt = (name, fallback) => {
  const i = args.indexOf(`--${name}`);
  return i === -1 ? fallback : args[i + 1];
};

const nodeSrc = opt("node-src");
if (!nodeSrc) throw new Error("--node-src must point to the pinned Node checkout");
const { TABLES, buildCreateTableSql } = await import(pathToFileURL(resolve(nodeSrc, "src/lib/db/schema.js")));
const out = resolve(opt("out", resolve(here, "../.tmp/fixture.sqlite")));
const mockBase = opt("mock-base", "http://127.0.0.1:20999/v1");
const mockClaudeBase = opt("mock-claude-base", "http://127.0.0.1:20999");
for (const base of [mockBase, mockClaudeBase]) {
  const url = new URL(base);
  if (url.protocol !== "http:" || url.hostname !== "127.0.0.1" || !url.port || url.username || url.password) {
    throw new Error("Fixture upstreams must use HTTP loopback with explicit ports");
  }
}
const now = "2026-12-09T00:00:00.000Z";

mkdirSync(dirname(out), { recursive: true });
rmSync(out, { force: true });

const db = new DatabaseSync(out);
db.exec("PRAGMA journal_mode = WAL;");

for (const [name, def] of Object.entries(TABLES)) {
  db.exec(buildCreateTableSql(name, def));
  for (const idx of def.indexes || []) db.exec(idx);
}

const insert = (table, cols, rows) => {
  const sql = `INSERT INTO ${table}(${cols.join(",")}) VALUES(${cols.map(() => "?").join(",")})`;
  const stmt = db.prepare(sql);
  for (const row of rows) stmt.run(...cols.map((c) => row[c]));
};

const OPENAI_NODE = "openai-compatible-chat-mocknode01";
const CLAUDE_NODE = "anthropic-compatible-mocknode01";
const CONN_A = "conn-mock-a";
const CONN_B = "conn-mock-b";
const CONN_CLAUDE = "conn-claude-a";
const KEY_FULL = "sk-parity-full";
const KEY_RESTRICTED = "sk-parity-restricted";

db.exec("BEGIN");
insert("_meta", ["key", "value"], [{ key: "schemaVersion", value: "2" }]);
insert("settings", ["id", "data"], [
  {
    id: 1,
    data: JSON.stringify({
      requireApiKey: true,
      requireLogin: true,
      comboStrategy: "fallback",
      // Deterministic routing: no random pick, no fusion, no smart choice.
      providerStrategies: {},
      disabledModels: [],
    }),
  },
]);

insert("providerNodes", ["id", "type", "name", "data", "createdAt", "updatedAt"], [
  {
    id: OPENAI_NODE,
    type: "openai-compatible",
    name: "Mock OpenAI",
    data: JSON.stringify({ prefix: "mock", apiType: "chat", baseUrl: mockBase }),
    createdAt: now,
    updatedAt: now,
  },
  {
    id: CLAUDE_NODE,
    type: "anthropic-compatible",
    name: "Mock Claude",
    data: JSON.stringify({ prefix: "mockclaude", baseUrl: mockClaudeBase }),
    createdAt: now,
    updatedAt: now,
  },
]);

const connData = (apiKey, extra = {}) =>
  JSON.stringify({
    apiKey,
    providerSpecificData: { apiType: "chat", nodeName: "Mock OpenAI", baseUrl: mockBase, ...extra },
  });

insert(
  "providerConnections",
  ["id", "provider", "authType", "name", "email", "priority", "isActive", "data", "createdAt", "updatedAt"],
  [
    { id: CONN_A, provider: OPENAI_NODE, authType: "apikey", name: "Mock A", email: null, priority: 1, isActive: 1, data: connData("sk-mock-upstream-a"), createdAt: now, updatedAt: now },
    { id: CONN_B, provider: OPENAI_NODE, authType: "apikey", name: "Mock B", email: null, priority: 2, isActive: 1, data: connData("sk-mock-upstream-b"), createdAt: now, updatedAt: now },
    {
      id: CONN_CLAUDE,
      provider: CLAUDE_NODE,
      authType: "apikey",
      name: "Mock Claude",
      email: null,
      priority: 1,
      isActive: 1,
      data: JSON.stringify({
        apiKey: "sk-mock-upstream-c",
        providerSpecificData: { nodeName: "Mock Claude", baseUrl: mockClaudeBase },
      }),
      createdAt: now,
      updatedAt: now,
    },
  ],
);

insert("apiKeys", ["id", "key", "name", "machineId", "isActive", "createdAt", "accessRestricted", "accessAllow"], [
  { id: "key-full", key: KEY_FULL, name: "parity full", machineId: "parity-machine", isActive: 1, createdAt: now, accessRestricted: 0, accessAllow: "[]" },
  {
    id: "key-restricted",
    key: KEY_RESTRICTED,
    name: "parity restricted",
    machineId: "parity-machine",
    isActive: 1,
    createdAt: now,
    accessRestricted: 1,
    accessAllow: JSON.stringify(["combo-mock"]),
  },
]);

insert("kv", ["scope", "key", "value"], [
  { scope: "modelAliases", key: "parity-echo-alias", value: JSON.stringify(OPENAI_NODE + "/echo") },
  { scope: "modelAliases", key: "parity-broken-alias", value: JSON.stringify("nope/missing") },
]);

insert("combos", ["id", "name", "kind", "models", "createdAt", "updatedAt"], [
  { id: "combo-mock", name: "combo-mock", kind: null, models: JSON.stringify(["mock/echo"]), createdAt: now, updatedAt: now },
  {
    id: "combo-fallback",
    name: "combo-fallback",
    kind: null,
    models: JSON.stringify(["mock/overload", "mock/echo"]),
    createdAt: now,
    updatedAt: now,
  },
  {
    id: "combo-midfail",
    name: "combo-midfail",
    kind: null,
    models: JSON.stringify(["mock/fail-mid", "mock/echo"]),
    createdAt: now,
    updatedAt: now,
  },
  {
    id: "combo-cross",
    name: "combo-cross",
    kind: null,
    models: JSON.stringify(["mock/overload", "mockclaude/echo"]),
    createdAt: now,
    updatedAt: now,
  },
  ...[
    ["combo-account-quota", "account-quota"],
    ["combo-ambiguous-throttle", "ambiguous-throttle"],
    ["combo-request-throttle", "request-throttle"],
  ].map(([name, model]) => ({
    id: name, name, kind: null, models: JSON.stringify([`mock/${model}`, "mock/echo"]), createdAt: now, updatedAt: now,
  })),
  {
    id: "combo-precommit",
    name: "combo-precommit",
    kind: null,
    models: JSON.stringify(["mock/unavailable", "mockclaude/echo"]),
    createdAt: now,
    updatedAt: now,
  },
]);

insert(
  "usageHistory",
  ["timestamp", "provider", "model", "connectionId", "apiKey", "endpoint", "promptTokens", "completionTokens", "cost", "status", "tokens", "meta"],
  [1, 2, 3].map((n) => ({
    timestamp: `2026-12-0${n}T00:00:00.000Z`,
    provider: OPENAI_NODE,
    model: "mock/echo",
    connectionId: CONN_A,
    apiKey: "key-full",
    endpoint: "/v1/chat/completions",
    promptTokens: 11,
    completionTokens: 7,
    cost: 0,
    status: "ok",
    tokens: JSON.stringify({ prompt_tokens: 11, completion_tokens: 7 }),
    meta: JSON.stringify({ fixture: true }),
  })),
);

insert("usageDaily", ["dateKey", "data"], [
  { dateKey: "2026-12-01", data: JSON.stringify({ requests: 3, promptTokens: 33, completionTokens: 21 }) },
]);

insert(
  "requestDetails",
  ["id", "timestamp", "provider", "model", "connectionId", "status", "data"],
  [
    {
      id: "rd-fixture-1",
      timestamp: now,
      provider: OPENAI_NODE,
      model: "mock/echo",
      connectionId: CONN_A,
      status: "ok",
      data: JSON.stringify({ fixture: true, endpoint: "/v1/chat/completions" }),
    },
  ],
);

db.exec("COMMIT");
db.exec("PRAGMA wal_checkpoint(TRUNCATE);");
db.close();

const manifest = {
  generatedAt: new Date().toISOString(),
  schemaVersion: 2,
  nodeSha: execFileSync("git", ["-C", nodeSrc, "rev-parse", "HEAD"], { encoding: "utf8" }).trim(),
  mockBase,
  counts: { providerNodes: 2, providerConnections: 3, apiKeys: 2, combos: 8, usageHistory: 3, usageDaily: 1, requestDetails: 1 },
  ids: { OPENAI_NODE, CLAUDE_NODE, CONN_A, CONN_B, CONN_CLAUDE, KEY_FULL, KEY_RESTRICTED },
  secrets: ["sk-parity-full", "sk-parity-restricted", "sk-mock-upstream-a", "sk-mock-upstream-b", "sk-mock-upstream-c"],
};
writeFileSync(`${out}.manifest.json`, JSON.stringify(manifest, null, 2));
console.log(JSON.stringify({ ok: true, out, manifest: `${out}.manifest.json` }));
