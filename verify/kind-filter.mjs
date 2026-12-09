// verify/kind-filter.mjs — runs the property checker and keeps the
// checks of one property kind, so each ledger row's command prints and
// fails on its own property. The ledger row for kind <k> runs:
//
//   node verify/kind-filter.mjs <k>
//
// It writes the same report to .100x/must-not-break/properties-<k>.txt
// (a convenience record for the run; the exit code is the record that
// counts). Exit 2 means the model could not be read; 1 means a check
// of this kind failed; 0 means it holds.

import { spawnSync } from "node:child_process";
import { mkdirSync, writeFileSync } from "node:fs";

const KINDS = {
  state: (name) => name.startsWith("inv:state:"),
  transition: (name) => name === "pure" || name === "deadlock" || name === "coverage",
  precondition: (name) => name.startsWith("guard:"),
  postcondition: (name) => name.startsWith("post:") || name.startsWith("pinned:"),
  invariant: (name) => name.startsWith("inv:") && !name.startsWith("inv:state:"),
  liveness: (name) => name.startsWith("live:"),
};

const kind = process.argv[2];
if (!KINDS[kind]) {
  console.error("kind-filter: a kind is state, transition, precondition, postcondition, invariant or liveness, and it is " + JSON.stringify(kind));
  process.exit(2);
}

const r = spawnSync(process.execPath, [new URL("./check.mjs", import.meta.url).pathname, "--json"], { encoding: "utf8" });
if (r.error) { console.error("kind-filter: " + r.error.message); process.exit(2); }
if (r.status === 2) { process.stderr.write(r.stderr); process.exit(2); }
if (r.status !== 0 && r.status !== 1) { console.error("kind-filter: the checker died with code " + r.status); process.exit(2); }

let j;
try {
  j = JSON.parse(r.stdout);
} catch {
  // The checker failed before it could report (a whole-result test, or
  // a crash): the failing output on stderr is the record.
  console.error("kind-filter: the checker produced no report:\n" + (r.stderr || r.stdout || "(nothing)"));
  process.exit(1);
}
const keep = j.checks.filter((c) => KINDS[kind](c.name));
const lines = [];
lines.push(`Kind ${kind} of ${j.model}: ${j.states} states, ${j.transitions} transitions, deepest path ${j.depth}.`);
lines.push(j.exhaustive
  ? "Exhaustive. Every reachable state was visited, so a pass is a proof for this model and these bounds."
  : `BOUNDED. The exploration stopped at a bound (${(j.stoppedBy || []).join(", ") || "states"}). A pass means nothing was found in what was visited, not a proof, and liveness is not decided.`);
for (const a of j.assumptions) lines.push("  assumes " + a);
for (const c of keep) lines.push((c.ok ? "pass  " : "FAIL  ") + c.name + ". " + c.detail);
if (!keep.length) lines.push("no check of this kind ran");
const out = lines.join("\n") + "\n";
process.stdout.write(out);
try {
  mkdirSync(".100x/must-not-break", { recursive: true });
  writeFileSync(`.100x/must-not-break/properties-${kind}.txt`, out);
} catch { /* the record file is a convenience; the exit code is the record */ }
process.exitCode = keep.every((c) => c.ok) ? 0 : 1;
