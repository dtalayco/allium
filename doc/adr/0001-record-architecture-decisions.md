# 0001: Record architecture decisions

- Status: Accepted
- Date: 2026-12-07
- Deciders: project owner, approving the plan that established
  this workflow

## Context

Open decisions live in `doc/proposals.md`. Each entry carries context,
alternatives and at most a leaning. A leaning is a starting point for
discussion, not a decision. Once a question is decided, the reasoning
needs a permanent home. Later readers, including assistant sessions
resuming the project, must be able to consult it before re-litigating
or building against a misunderstanding.

## Decision

Every accepted architecture decision is recorded as a numbered ADR in
`doc/adr/`, one file per decision, following `template.md`: status,
date, deciders, context, decision, consequences and pointers. An
accepted ADR is not edited. A later decision that overturns it is a
new ADR that supersedes it. The matching `proposals.md` entry reduces
to a link, so `proposals.md` holds only open questions.

## Consequences

- Decisions keep a dated, permanent record of why, separate from the
  open-question list.
- `proposals.md`, ADRs and issues cross-reference each other. The
  clarification sessions and the POC's issue flow trace back to them.
- Phase 0's other housekeeping (README, CONTRIBUTING, issue
  templates) stays open. This ADR establishes the decision record the
  workflow needs.

## Pointers

- `doc/plan.md`, "Proposed Document Set" (the decision workflow)
- `doc/proposals.md` (open decision points)
- `doc/adr/template.md`