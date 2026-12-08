# 0001: Record architecture decisions

- **Status:** Accepted
- **Date:** 2026-12-07
- **Deciders:** project owner, approving the plan that established
  this workflow

## Context

Open decisions live in `doc/proposals.md` as entries with context,
alternatives and at most a leaning; a leaning is "only a starting
point for discussion. It is not a decision." Once a question is
decided, the reasoning needs a permanent home that later readers —
including assistant sessions resuming the project — can consult
before re-litigating or building against a misunderstanding.

## Decision

Every accepted architecture decision is recorded as a numbered ADR in
`doc/adr/`, one file per decision, following `template.md`: status,
date, deciders, context, decision, consequences and pointers. An
accepted ADR is not edited; a later decision that overturns it is a
new ADR that supersedes it. The corresponding `proposals.md` entry is
reduced to a link to the ADR, so `proposals.md` holds only open
questions.

## Consequences

- Decisions keep a dated, permanent record of why, separate from the
  open-question list.
- `proposals.md`, ADRs and issues cross-reference each other; the
  clarification sessions and the POC's issue flow both trace back to
  them.
- Phase 0's other housekeeping (README, CONTRIBUTING, issue
  templates) stays open; this ADR establishes the decision record the
  workflow needs.

## Pointers

- `doc/plan.md`, "Proposed Document Set" (the decision workflow)
- `doc/proposals.md` (open decision points)
- `doc/adr/template.md`