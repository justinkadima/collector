---
status: backlog
milestone: 0.8
priority: P0
rank: 5
id: R04
depends: BASE
---

## Acceptance criteria

- [ ] Add a content-based revision token to page reads and compare it atomically for writes, including existing file disappearance.
- [ ] Preserve expectMod compatibility for old clients while making new UI writes revision-aware.
- [ ] Verify same-millisecond external edits, metadata-only changes, rename and concurrent writers without data loss.
- [ ] Never silently overwrite an external version or resurrect a removed path.

## Evidence

Pending implementation and verification.
