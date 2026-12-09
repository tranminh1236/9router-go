#!/usr/bin/env node
// Build the Node/Go parity matrix from the per-case evidence JSON written by
// run-all.sh and t006.mjs. Nothing here touches a server: it only reads files,
// so it is safe to re-run at any time.
//
//   node compare.mjs --work /path/to/scratch
//
// Writes <work>/evidence/parity-matrix.json and .md and prints the markdown.
import { readFileSync, writeFileSync, existsSync } from "node:fs";
import { resolve, join } from "node:path";
import { loadProvenance, verifySameProvenance } from "./provenance.mjs";

const args = process.argv.slice(2);
const opt = (n, d) => {
  const i = args.indexOf(`--${n}`);
  return i === -1 ? d : args[i + 1];
};
const WORK = opt("work", resolve(import.meta.dirname, "../.tmp"));
const EVIDENCE = join(WORK, "evidence");
const provenance = loadProvenance(WORK);
const CASES = ["T-001", "T-002", "T-003", "T-004", "T-004b", "T-004c", "T-004d", "T-004e", "T-004f", "T-004g", "T-004h", "T-005", "T-007"];

const readJson = (p) => (existsSync(p) ? JSON.parse(readFileSync(p, "utf8")) : null);

// A check is either a strict `pass`, an `observe` (recorded so a difference is
// visible without asserting one stack is right), or `not-run`.
function classify(check) {
  if (!check) return "missing";
  if (check.kind === "not-run") return "not-run";
  if (check.kind === "observe") return "observe";
  return check.pass ? "pass" : "fail";
}

const rows = [];
let missingCases = 0;
const failures = [];


for (const id of CASES) {
  const node = readJson(join(EVIDENCE, `${id}.node.json`));
  const go = readJson(join(EVIDENCE, `${id}.go.json`));
  for (const [target, file] of [["node", node], ["go", go]]) {
    if (!file) continue;
    verifySameProvenance(provenance, file.provenance);
    if (file.target !== target || file.sha !== provenance[target + "Sha"] || file.cases?.length !== 1 || file.cases[0].id !== id) {
      throw new Error("Evidence target, revision or case ID differs from " + id + "." + target);
    }
  }
  const nodeCase = node?.cases?.[0];
  const goCase = go?.cases?.[0];
  for (const result of [nodeCase, goCase]) {
    if (!result || result.result === "not-run") missingCases++;
  }
  const title = nodeCase?.title || goCase?.title || id;
  const byName = (c) => new Map((c?.checks || []).map((x) => [x.name, x]));

  const nodeChecks = byName(nodeCase);
  const goChecks = byName(goCase);
  const names = [...new Set([...nodeChecks.keys(), ...goChecks.keys()])];

  for (const name of names) {
    const n = nodeChecks.get(name);
    const g = goChecks.get(name);
    const row = {
      id,
      title,
      check: name,
      node: classify(n),
      go: classify(g),
      nodeActual: n?.actual,
      goActual: g?.actual,
      nodeExpected: n?.expected,
      goExpected: g?.expected,
      // Prefer the note from whichever side broke: on a parity break that is the
      // stack whose behaviour needs explaining, not the reference one.
      note: [n, g].find((c) => c && c.pass === false)?.note || n?.note || g?.note || "",
    };
    rows.push(row);
    // A parity break is where both stacks ran an assertion and disagree, or
    // where one stack fails its own contract. `observe` never counts.
    if (row.node === "fail" || row.go === "fail") failures.push(row);
  }
}

// T-006 is a single cross-stack flow, not a per-target case.
const t006 = readJson(join(EVIDENCE, "T-006.backup-restore.json"));
if (!t006) missingCases++;
if (t006) {
  verifySameProvenance(provenance, t006.provenance);
  if (t006.nodeSha !== provenance.nodeSha || t006.goSha !== provenance.goSha || t006.id !== "T-006") {
    throw new Error("T-006 revisions or case ID differ from the run provenance");
  }
  const schema = readJson(join(EVIDENCE, "T-006.schema-delta.json"));
  verifySameProvenance(provenance, schema?.provenance);
  for (const c of t006.checks || []) {
    rows.push({
      id: "T-006",
      title: t006.title,
      check: c.name,
      node: "flow",
      go: c.pass ? "pass" : "fail",
      nodeActual: "—",
      goActual: c.actual,
      goExpected: c.expected,
      note: "",
    });
    if (!c.pass) failures.push(rows.at(-1));
  }
}

const counts = (pred) => rows.filter(pred).length;
const summary = {
  total: rows.length,
  nodePass: counts((r) => r.node === "pass"),
  nodeFail: counts((r) => r.node === "fail"),
  goPass: counts((r) => r.go === "pass"),
  goFail: counts((r) => r.go === "fail"),
  observes: counts((r) => r.node === "observe" || r.go === "observe"),
  notRun: counts((r) => r.node === "not-run" || r.go === "not-run"),
  parityBreaks: failures.length,
  missingCases,
};

writeFileSync(
  join(EVIDENCE, "parity-matrix.json"),
  JSON.stringify({ generatedAt: new Date().toISOString(), provenance, summary, rows }, null, 2),
);

const icon = (v) =>
  ({ pass: "✅", fail: "❌", observe: "👁", "not-run": "⏭", missing: "—", flow: "↔" })[v] || "?";
const md = [];
md.push(`# Node vs Go parity matrix`);
md.push("");
md.push(
  `Node ${provenance.nodeSha} vs Go ${provenance.goSha}, harness tree ${provenance.harnessTree}. ✅ pass · ❌ fail · 👁 observe (recorded, not asserted) · ⏭ not-run`,
);
md.push("");
md.push(
  `**${summary.parityBreaks} parity breaks** out of ${summary.total} checks. Node ${summary.nodePass}P/${summary.nodeFail}F, Go ${summary.goPass}P/${summary.goFail}F.`,
);
md.push("");
let lastCase = null;
for (const r of rows) {
  if (r.id !== lastCase) {
    md.push("");
    md.push(`## ${r.id} — ${r.title}`);
    md.push("");
    md.push("| Check | Node | Go | Node actual | Go actual |");
    md.push("|---|---|---|---|---|");
    lastCase = r.id;
  }
  const fmt = (v) => (v === undefined ? "—" : "`" + String(v).replace(/\|/g, "\\|") + "`");
  md.push(
    `| ${r.check.replace(/\|/g, "\\|")} | ${icon(r.node)} ${r.node} | ${icon(r.go)} ${r.go} | ${fmt(r.nodeActual)} | ${fmt(r.goActual)} |`,
  );
}
md.push("");
md.push("## Parity breaks");
md.push("");
if (!failures.length) md.push("None.");
for (const f of failures) {
  md.push(
    `- **${f.id} · ${f.check}** — expected \`${JSON.stringify(f.node === "fail" ? f.nodeExpected : f.goExpected)}\`; Node: ${f.node} (\`${JSON.stringify(f.nodeActual)}\`), Go: ${f.go} (\`${JSON.stringify(f.goActual)}\`)${f.note ? ` — ${f.note}` : ""}`,
  );
}
const markdown = md.join("\n") + "\n";
writeFileSync(join(EVIDENCE, "parity-matrix.md"), markdown);
console.log(markdown);

if (missingCases || failures.length) process.exitCode = 1;
