import { execFileSync } from "node:child_process";
import { createHash, randomUUID } from "node:crypto";
import { readFileSync, realpathSync, writeFileSync } from "node:fs";
import { join } from "node:path";

const versions = Object.fromEntries(
  readFileSync(join(import.meta.dirname, process.env.PARITY_NODE_VERSIONS || "versions.env"), "utf8").trim().split("\n").map((line) => line.split("=")),
);
const git = (repo, ...args) => execFileSync("git", ["-C", repo, ...args], { encoding: "utf8" }).trim();
const digest = (path) => createHash("sha256").update(readFileSync(path)).digest("hex");
const shaPattern = /^[a-f0-9]{40}$/;

export function verifyInputs({ goSrc, goBin, goSha, nodeSrc }) {
  if (!shaPattern.test(goSha || "") || git(goSrc, "rev-parse", "HEAD") !== goSha) {
    throw new Error("The Go checkout must match the expected full GO_SHA");
  }
  const nodeSha = git(nodeSrc, "rev-parse", "HEAD");
  if (nodeSha !== versions.NODE_SHA || git(nodeSrc, "rev-parse", versions.NODE_TAG + "^{commit}") !== nodeSha) {
    throw new Error("The Node checkout and tag must match the pinned Node SHA");
  }
  for (const repo of [goSrc, nodeSrc]) {
    if (git(repo, "status", "--porcelain", "--untracked-files=no")) {
      throw new Error("Parity requires committed source in both checkouts");
    }
  }
  if (process.versions.node !== versions.NODE_VERSION) throw new Error("Node runtime differs from the parity pin");
  const metadata = execFileSync("go", ["version", "-m", goBin], { encoding: "utf8" });
  const fields = new Map(metadata.split("\n").filter((line) => line.startsWith("\tbuild\t")).map((line) => line.slice(7).split("=", 2)));
  if (fields.get("vcs") !== "git" || fields.get("vcs.revision") !== goSha || fields.get("vcs.modified") !== "false") {
    throw new Error("Go binary VCS metadata must match GO_SHA and report vcs.modified=false");
  }
  if (!metadata.split("\n", 1)[0].endsWith(" " + versions.GO_VERIFIED_TOOLCHAIN)) {
    throw new Error("Go binary was built with a different toolchain");
  }
  const lockDigest = (relativePath, fallback) => {
    const tracked = git(nodeSrc, "ls-files", "--", relativePath) === relativePath;
    const expected = tracked
      ? createHash("sha256").update(execFileSync("git", ["-C", nodeSrc, "show", "HEAD:" + relativePath])).digest("hex")
      : digest(join(import.meta.dirname, "locks", fallback));
    const actual = digest(join(nodeSrc, relativePath));
    if (actual !== expected) throw new Error("Node lockfile differs from its pinned input: " + relativePath);
    return actual;
  };
  return {
    nodeTag: versions.NODE_TAG,
    nodeSha,
    goSha,
    harnessTree: git(goSrc, "rev-parse", "HEAD:docs/parity/harness"),
    nodeVersion: process.versions.node,
    goVersion: versions.GO_VERIFIED_TOOLCHAIN,
    goBinarySHA256: digest(goBin),
    nodeRootLockSHA256: lockDigest("package-lock.json", versions.NODE_ROOT_LOCK || "node-root.package-lock.json"),
    nodeTestsLockSHA256: lockDigest("tests/package-lock.json", "node-tests.package-lock.json"),
  };
}

export function loadProvenance(work) {
  return JSON.parse(readFileSync(join(work, "evidence/provenance.json"), "utf8"));
}

export function fixtureDigest(work) {
  return digest(join(work, "fixtures/fixture.sqlite"));
}

export function verifySameProvenance(expected, actual) {
  if (!actual || Object.keys(expected).length !== Object.keys(actual).length ||
      Object.entries(expected).some(([key, value]) => actual[key] !== value)) {
    throw new Error("Evidence provenance differs from this run");
  }
}

if (process.argv[1] && realpathSync(process.argv[1]) === import.meta.filename) {
  const [goSrc, goBin, goSha, nodeSrc, work] = process.argv.slice(2);
  const inputs = verifyInputs({ goSrc, goBin, goSha, nodeSrc });
  if (work) {
    const evidence = { ...inputs, runId: randomUUID(), fixtureSHA256: fixtureDigest(work) };
    writeFileSync(join(work, "evidence/provenance.json"), JSON.stringify(evidence, null, 2), { flag: "wx" });
  }
}
