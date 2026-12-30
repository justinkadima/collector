---
status: backlog
milestone: 1.0
priority: P0
rank: 24
id: M03
depends: M01, R04
---

## Acceptance criteria

- [ ] Read supplies a content revision; new update/delete/rename operations require matching revision or an explicit intentional override.
- [ ] Safe append/retry and targeted patch avoid unnecessary full-page replacement.
- [ ] Document backward compatibility and versioned behavior for existing clients.
- [ ] Test simultaneous independent agents, external edits, stale revision and absent files.

## Evidence

Pending implementation and verification.
