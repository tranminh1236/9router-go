#!/usr/bin/env node
// Run the P0 parity cases against one gateway and write a JSON evidence file.
//
//   node run.mjs --target node --base http://127.0.0.1:20228 \
//        --mock http://127.0.0.1:20999 \
//        --out ../../parity-evidence/T-001-005.node.json
//
// The target is identified by the base URL only; both gateways are driven by
// the same fixture, the same mock upstream and the same client code, so a
// differing result is the gateway's, not the harness's.
import { writeFileSync, mkdirSync, readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { CASES } from "./cases.mjs";

const args = process.argv.slice(2);
const opt = (name, fallback) => {
  const i = args.indexOf(`--${name}`);
  return i === -1 ? fallback : args[i + 1];
};

const target = opt("target", "unknown");
const base = opt("base", "http://127.0.0.1:20228").replace(/\/$/, "");
const mockBase = opt("mock", "http://127.0.0.1:20999").replace(/\/$/, "");
const out = opt("out", null);
const only = (opt("cases", "") || "")
  .split(",")
  .map((s) => s.trim())
  .filter(Boolean);
const manifestPath = opt("manifest", resolve(import.meta.dirname, "../.tmp/fixture.sqlite.manifest.json"));
const sha = opt("sha", "");
const provenance = JSON.parse(readFileSync(opt("provenance"), "utf8"));
if (!["node", "go"].includes(target) || sha !== provenance[target + "Sha"]) {
  throw new Error("The evidence target does not match the run provenance");
}

const manifest = JSON.parse(readFileSync(manifestPath, "utf8"));
const ctx = {
  target,
  manifest,
  base,
  mockBase,
  key: manifest.secrets[0],
  restrictedKey: manifest.secrets[1],
  password: opt("password", "parity-pass"),
};

const startedAt = new Date().toISOString();
const results = [];
for (const [id, fn] of Object.entries(CASES)) {
  if (only.length && !only.includes(id)) continue;
  try {
    const res = await fn(ctx);
    results.push(res);
    console.log(`${res.result.toUpperCase()} ${id} ${res.title}`);
    for (const c of res.checks.filter((c) => !c.pass && !c.notRun)) {
      console.log(`   - ${c.name}: expected ${JSON.stringify(c.expected)} got ${JSON.stringify(c.actual)}${c.note ? ` (${c.note})` : ""}`);
    }
  } catch (err) {
    results.push({ id, title: id, result: "not-run", error: String(err?.stack || err), checks: [] });
    console.log(`ERROR ${id}: ${err}`);
  }
}

const payload = {
  target,
  base,
  mockBase,
  sha,
  provenance,
  startedAt,
  finishedAt: new Date().toISOString(),
  host: { platform: process.platform, arch: process.arch, node: process.version },
  summary: {
    pass: results.filter((r) => r.result === "pass").length,
    observe: results.filter((r) => r.result === "observe").length,
    fail: results.filter((r) => r.result === "fail").length,
    notRun: results.filter((r) => r.result === "not-run").length,
  },
  cases: results,
};

if (out) {
  mkdirSync(dirname(resolve(out)), { recursive: true });
  writeFileSync(resolve(out), JSON.stringify(payload, null, 2));
  console.log(`wrote ${resolve(out)}`);
}
console.log(JSON.stringify(payload.summary));

if (payload.summary.fail || payload.summary.notRun || !results.length) process.exitCode = 1;
