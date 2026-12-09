// Write the only artifact allowed out of the parity scratch directory.
// Release inputs, counts, booleans and hashes are safe to publish. Gateway
// payloads, stdout, request logs, fixture DBs and backups stay in scratch.
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { loadProvenance, verifySameProvenance } from "./provenance.mjs";

const [work, output] = process.argv.slice(2);
const evidence = join(work, "evidence");
const read = (file) => JSON.parse(readFileSync(join(evidence, file), "utf8"));
const provenance = loadProvenance(work);
const matrix = read("parity-matrix.json");
const schema = read("T-006.schema-delta.json");
const rollback = read("T-006.backup-restore.json");
for (const result of [matrix, schema, rollback]) verifySameProvenance(provenance, result.provenance);
const nodeContract = read("node-contract.json");
const counts = {};
for (const key of ["numTotalTests", "numPassedTests", "numFailedTests", "numPendingTests", "numTotalTestSuites"]) {
  const value = nodeContract[key];
  if (!Number.isSafeInteger(value) || value < 0) throw new Error("Missing Node contract count: " + key);
  counts[key] = value;
}
const artifact = {
  provenance,
  matrix: matrix.summary,
  rollback: rollback.summary,
  nodeContract: counts,
  schema: {
    addedTables: schema.addedTables.length,
    addedColumns: schema.addedColumns.length,
    removedColumns: schema.removedColumns.length,
  },
};
mkdirSync(output, { recursive: true });
writeFileSync(join(output, "p0-summary.json"), JSON.stringify(artifact, null, 2) + "\n");
