---
status: ready
milestone: 0.8
priority: P0
rank: 3
id: R04
depends: BASE
---

## Acceptance criteria

- [ ] Add a content-based revision token to page reads and compare it atomically for writes, including existing file disappearance.
- [ ] Preserve expectMod compatibility for old clients while making new UI writes revision-aware.
- [ ] Verify same-millisecond external edits, metadata-only changes, rename and concurrent writers without data loss.
- [ ] Never silently overwrite an external version or resurrect a removed path.

## Evidence

Baseline evidence (2026-12-30): TestUpdateHonoursModTime failed 4 of 10 isolated runs on the unchanged pre-R01 code because consecutive writes shared a millisecond mtime. The legacy timestamp test now uses a genuinely distinct stamp rather than relying on timing; R04 must add the real same-millisecond content-revision regression and fix the underlying limitation. Prioritize this before broader editing features.
