#!/usr/bin/env node
// T-006: synthetic Node DB -> Go open -> Go backup export -> Go restore into a
// fresh data dir -> rollback to the Node copy.
//
// Everything runs on copies of the synthetic fixture. No live database, no
// real credential, and the only ports touched are 20232/20234/20235/20236.
//
//   node t006.mjs --work /path/to/scratch --repo /path/to/node-checkout \
//        --go-bin /path/to/9router-go --go-src /path/to/go-src
import { spawn } from "node:child_process";
import { createHash } from "node:crypto";
import { createServer } from "node:net";
import { DatabaseSync } from "node:sqlite";
import { cpSync, mkdirSync, rmSync, writeFileSync, readFileSync, existsSync } from "node:fs";
import { resolve, join } from "node:path";
import { fixtureDigest, loadProvenance, verifyInputs, verifySameProvenance } from "./provenance.mjs";

const args = process.argv.slice(2);
const opt = (n, d) => {
  const i = args.indexOf(`--${n}`);
  return i === -1 ? d : args[i + 1];
};
const WORK = opt("work", resolve(import.meta.dirname, "../.tmp"));
const REPO = resolve(opt("repo", process.env.NODE_SRC));
const GO_BIN = resolve(opt("go-bin", join(WORK, "go-src/9router-go")));
const GO_SRC = opt("go-src", join(WORK, "go-src"));
const PASSWORD = opt("password", "parity-pass");
const NODE_PORT = opt("node-port", 20232);
const GO_PORT = opt("go-port", 20234);
const GO2_PORT = opt("go-restore-port", 20235);
const NODE2_PORT = opt("node-rollback-port", 20236);

const fixture = join(WORK, "fixtures/fixture.sqlite");
const snapshot = join(WORK, "fixtures/snapshot-node-written.sqlite");
const evidencePath = join(WORK, "evidence/T-006.backup-restore.json");
const manifest = JSON.parse(readFileSync(`${fixture}.manifest.json`, "utf8"));
const provenance = loadProvenance(WORK);
const inputs = verifyInputs({ goSrc: GO_SRC, goBin: GO_BIN, goSha: process.env.GO_SHA, nodeSrc: REPO });
verifySameProvenance(provenance, { ...inputs, runId: provenance.runId, fixtureSHA256: fixtureDigest(WORK) });
const { nodeSha, goSha } = provenance;
if (nodeSha !== manifest.nodeSha) throw new Error("Node checkout does not match the fixture baseline");
for (const envFile of [".env", ".env.local", ".env.production", ".env.production.local"]) {
  if (existsSync(join(REPO, envFile))) throw new Error("Use a disposable Node checkout without " + envFile);
}
const mockURL = new URL(manifest.mockBase);
if (mockURL.protocol !== "http:" || mockURL.hostname !== "127.0.0.1" || !mockURL.port) {
  throw new Error("The fixture must use a loopback mock with an explicit port");
}
const children = new Set();
process.on("exit", () => {
  for (const child of children) {
    try { process.kill(-child.pid, "SIGTERM"); } catch {}
  }
});

const checks = [];
const judge = (name, expected, actual, extra = {}) => {
  const c = { name, expected, actual, pass: JSON.stringify(expected) === JSON.stringify(actual), ...extra };
  checks.push(c);
  console.log(`${c.pass ? "PASS" : "FAIL"} ${name}${c.pass ? "" : ` (expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)})`}`);
  return c;
};

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
async function waitHealth(url, tries = 80) {
  for (let i = 0; i < tries; i++) {
    try {
      const r = await fetch(url);
      if (r.ok) return true;
    } catch {}
    await sleep(250);
  }
  return false;
}

function start(kind, { port, dataDir, extraEnv = {} }) {
  const env = {
    PATH: process.env.PATH,
    HOME: join(WORK, "home"),
    HOSTNAME: "127.0.0.1",
    HOST: "127.0.0.1",
    DATA_DIR: dataDir,
    INITIAL_PASSWORD: PASSWORD,
    PORT: String(port),
    NEXT_PUBLIC_BASE_URL: `http://127.0.0.1:${port}`,
    AUTO_UPDATE: "false",
    ...extraEnv,
  };
  const cwd = kind === "node" ? REPO : dataDir;
  const cmd = kind === "node" ? process.execPath : GO_BIN;
  const argv = kind === "node" ? ["custom-server.js", "--port", String(port), "--hostname", "127.0.0.1"] : ["serve"];
  const child = spawn(cmd, argv, { cwd, env, stdio: ["ignore", "pipe", "pipe"], detached: true });
  children.add(child);
  child.once("exit", () => children.delete(child));
  let log = "";
  child.stdout.on("data", (d) => (log += d));
  child.stderr.on("data", (d) => (log += d));
  return { child, log: () => log, kill: () => { try { process.kill(-child.pid, "SIGTERM"); } catch {} } };
}

async function stop(server) {
  server.kill();
  await sleep(1200);
}

function freshData(name) {
  const dir = join(WORK, "data", `t006-${name}`);
  rmSync(dir, { recursive: true, force: true });
  mkdirSync(join(dir, "db"), { recursive: true });
  return dir;
}

function dbCounts(path) {
  const db = new DatabaseSync(path, { readOnly: true });
  const tables = db.prepare("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%' ORDER BY name").all().map((r) => r.name);
  const counts = {};
  for (const t of tables) counts[t] = db.prepare(`SELECT COUNT(*) AS n FROM "${t}"`).get().n;
  const integrity = db.prepare("PRAGMA integrity_check").get();
  db.close();
  return { tables, counts, integrity: integrity?.integrity_check ?? Object.values(integrity || {})[0] };
}

function columns(path) {
  const db = new DatabaseSync(path, { readOnly: true });
  const out = {};
  for (const t of db.prepare("SELECT name FROM sqlite_master WHERE type='table' AND name NOT LIKE 'sqlite_%'").all()) {
    out[t.name] = db.prepare(`PRAGMA table_info("${t.name}")`).all().map((c) => c.name);
  }
  db.close();
  return out;
}

async function chat(base, model = "mock/echo", key = manifest.secrets[0]) {
  const res = await fetch(`${base}/v1/chat/completions`, {
    method: "POST",
    headers: { "content-type": "application/json", accept: "application/json", authorization: `Bearer ${key}` },
    body: JSON.stringify({ model, messages: [{ role: "user", content: "t006" }] }),
  });
  const text = await res.text();
  return { status: res.status, text };
}

async function login(base) {
  const res = await fetch(`${base}/api/auth/login`, {
    method: "POST",
    headers: { "content-type": "application/json" },
    body: JSON.stringify({ password: PASSWORD }),
  });
  const setCookie = res.headers.get("set-cookie") || "";
  const m = /auth_token=[^;]+/.exec(setCookie);
  return m ? m[0] : null;
}

for (const port of [mockURL.port, NODE_PORT, GO_PORT, GO2_PORT, NODE2_PORT]) {
  await new Promise((accept, reject) => {
    const check = createServer();
    check.once("error", reject);
    check.listen(Number(port), "127.0.0.1", () => check.close(accept));
  });
}
const startedAt = new Date().toISOString();
const mock = spawn(process.execPath, [join(import.meta.dirname, "mock-upstream.mjs")], {
  env: { ...process.env, MOCK_PORT: mockURL.port },
  detached: true,
  stdio: "ignore",
});
children.add(mock);
mock.once("exit", () => children.delete(mock));
mock.unref();
if (!(await waitHealth(new URL("/_ctl/health", mockURL)))) throw new Error("loopback mock did not start");

// 1. Node writes the fixture DB: start, one request, stop.
{
  const dir = freshData("node");
  cpSync(fixture, join(dir, "db/data.sqlite"));
  const node = start("node", { port: NODE_PORT, dataDir: dir });
  if (!(await waitHealth(`http://127.0.0.1:${NODE_PORT}/api/health`))) throw new Error("node did not start");
  const r = await chat(`http://127.0.0.1:${NODE_PORT}`);
  judge("Node writes a completion on the fixture DB", 200, r.status);
  await stop(node);
  // checkpoint WAL so the copied file is self-contained
  const db = new DatabaseSync(join(dir, "db/data.sqlite"));
  db.exec("PRAGMA wal_checkpoint(TRUNCATE)");
  db.close();
  const before = dbCounts(join(dir, "db/data.sqlite"));
  cpSync(join(dir, "db/data.sqlite"), snapshot);
  const snapshotHash = () => createHash("sha256").update(readFileSync(snapshot)).digest("hex");
  const originalHash = snapshotHash();
  judge("Node DB integrity_check", "ok", before.integrity);
  judge("Node DB has the fixture connections", 3, before.counts.providerConnections);
  judge("Node DB has written usage history", true, before.counts.usageHistory >= 4);

  // 2. Go opens a copy of the Node-written DB.
  const goDir = freshData("go");
  cpSync(snapshot, join(goDir, "db/data.sqlite"));
  const colsBefore = columns(join(goDir, "db/data.sqlite"));
  const go = start("go", { port: GO_PORT, dataDir: goDir });
  if (!(await waitHealth(`http://127.0.0.1:${GO_PORT}/api/health`))) throw new Error("go did not start");
  const goChat = await chat(`http://127.0.0.1:${GO_PORT}`);
  judge("Go serves a completion from the Node-written DB", 200, goChat.status);
  judge("Go answer carries the mock content", true, goChat.text.includes("pong"));
  const policyBefore = await chat(`http://127.0.0.1:${GO_PORT}`, "mock/echo", manifest.secrets[1]);
  judge("Go enforces imported SQLite allowlist", 403, policyBefore.status);

  const cookie = await login(`http://127.0.0.1:${GO_PORT}`);
  judge("Go dashboard login on the migrated DB", true, Boolean(cookie));

  // /api/providers is a usage-eligible view (empty for custom nodes by
  // design), so the row counts are read from the backup export, which walks
  // every table the way the rollback would.
  const exportRes = await fetch(`http://127.0.0.1:${GO_PORT}/api/settings/database`, {
    headers: { cookie, "x-9r-password": PASSWORD },
  });
  const exportText = await exportRes.text();
  let exported = null;
  try {
    exported = JSON.parse(exportText);
  } catch {}
  judge("Go backup export succeeds", 200, exportRes.status);
  judge("Go reads the Node provider connections", 3, exported?.providerConnections?.length);
  judge("backup contains api keys", 2, exported?.apiKeys?.length);
  judge("backup contains combos", before.counts.combos, exported?.combos?.length);
  await stop(go);

  const colsAfter = columns(join(goDir, "db/data.sqlite"));
  const added = Object.keys(colsAfter).flatMap((t) =>
    colsAfter[t].filter((c) => !(colsBefore[t] || []).includes(c)).map((c) => `${t}.${c}`),
  );
  const removed = Object.keys(colsBefore).flatMap((t) =>
    colsBefore[t].filter((c) => !(colsAfter[t] || []).includes(c)).map((c) => t + "." + c),
  );
  const after = dbCounts(join(goDir, "db/data.sqlite"));
  judge("Go DB integrity_check", "ok", after.integrity);
  judge("Go retains Node columns", [], removed);
  judge("Go did not drop or rename Node tables", true, before.tables.every((t) => after.tables.includes(t)));
  judge("Go did not lose config rows", true,
    ["providerConnections", "providerNodes", "apiKeys", "combos"].every((t) => after.counts[t] === before.counts[t]));
  console.log(`   [info] Go added columns: ${added.join(", ") || "(none)"}`);
  writeFileSync(join(WORK, "evidence/T-006.schema-delta.json"), JSON.stringify({ provenance, addedTables: after.tables.filter((t) => !before.tables.includes(t)), addedColumns: added, removedColumns: removed }, null, 2));

  // 3. Restore the Go backup into an empty Go data dir.
  const go2Dir = freshData("go2");
  const go2 = start("go", { port: GO2_PORT, dataDir: go2Dir });
  if (!(await waitHealth(`http://127.0.0.1:${GO2_PORT}/api/health`))) throw new Error("go2 did not start");
  const emptyExport = await fetch(`http://127.0.0.1:${GO2_PORT}/api/settings/database`, {
    headers: { "x-9r-password": PASSWORD },
  });
  const emptyBody = await emptyExport.text();
  let emptyPayload = null;
  try {
    emptyPayload = JSON.parse(emptyBody);
  } catch {}
  judge("fresh Go data dir starts empty", 0, emptyPayload?.providerConnections?.length ?? -1);

  const importRes = await fetch(`http://127.0.0.1:${GO2_PORT}/api/settings/database`, {
    method: "POST",
    headers: { "content-type": "application/json", "x-9r-password": PASSWORD },
    body: JSON.stringify(exported),
  });
  const importBody = await importRes.text();
  judge("Go restore accepts the export", 200, importRes.status);
  judge("restore reports success", true, importBody.includes("success"));

  const restoredExport = await fetch(`http://127.0.0.1:${GO2_PORT}/api/settings/database`, {
    headers: { "x-9r-password": PASSWORD },
  });
  const restoredExportBody = await restoredExport.text();
  let restored = null;
  try {
    restored = JSON.parse(restoredExportBody);
  } catch {}
  judge("restored connection count matches", 3, restored?.providerConnections?.length);
  judge("restored provider node count matches", 2, restored?.providerNodes?.length);
  judge("restored api key count matches", 2, restored?.apiKeys?.length);
  judge("restored combo count matches", before.counts.combos, restored?.combos?.length);
  const restoredChat = await chat(`http://127.0.0.1:${GO2_PORT}`);
  judge("restored Go instance serves traffic", 200, restoredChat.status);
  const policyAfter = await chat(`http://127.0.0.1:${GO2_PORT}`, "mock/echo", manifest.secrets[1]);
  judge("restored Go instance enforces the allowlist", 403, policyAfter.status);
  const allowedAfter = await chat(`http://127.0.0.1:${GO2_PORT}`, "combo-mock", manifest.secrets[1]);
  judge("restored Go instance serves the allowed combo", 200, allowedAfter.status);
  await stop(go2);

  // 4. Rollback: put the Node snapshot back and serve with Node again.
  judge("rollback source snapshot was never modified", true, originalHash === snapshotHash());
  const node2Dir = freshData("node2");
  cpSync(snapshot, join(node2Dir, "db/data.sqlite"));
  const node2 = start("node", { port: NODE2_PORT, dataDir: node2Dir });
  if (!(await waitHealth(`http://127.0.0.1:${NODE2_PORT}/api/health`))) throw new Error("node2 did not start");
  const rollback = await chat(`http://127.0.0.1:${NODE2_PORT}`);
  judge("rollback to the Node snapshot still serves traffic", 200, rollback.status);
  const rollbackPolicy = await chat("http://127.0.0.1:" + NODE2_PORT, "mock/echo", manifest.secrets[1]);
  judge("rollback retains the Node model policy", 403, rollbackPolicy.status);
  await stop(node2);
}

const summary = {
  pass: checks.filter((c) => c.pass).length,
  fail: checks.filter((c) => !c.pass).length,
};
const payload = {
  id: "T-006",
  title: "SQLite backup/restore across Node and Go",
  startedAt,
  finishedAt: new Date().toISOString(),
  nodeSha,
  goSha,
  provenance,
  summary,
  result: summary.fail === 0 ? "pass" : "fail",
  checks,
};
writeFileSync(evidencePath, JSON.stringify(payload, null, 2));
console.log(JSON.stringify(summary));

if (checks.some((check) => !check.pass)) process.exitCode = 1;
