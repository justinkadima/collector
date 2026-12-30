---
status: done
milestone: 0.8
priority: P0
rank: 3
id: R04
depends: BASE
---

## Acceptance criteria

- [x] Add a content-based revision token to page reads and compare it atomically for writes, including existing file disappearance.
- [x] Preserve expectMod compatibility for old clients while making new UI writes revision-aware.
- [x] Verify same-millisecond external edits, metadata-only changes, rename and concurrent writers without data loss.
- [x] Never silently overwrite an external version or resurrect a removed path.

## Evidence

Baseline evidence (2026-12-30): TestUpdateHonoursModTime failed 4 of 10 isolated runs on the unchanged pre-R01 code because consecutive writes shared a millisecond mtime. The legacy timestamp test now uses a genuinely distinct stamp rather than relying on timing; R04 must add the real same-millisecond content-revision regression and fix the underlying limitation. Prioritized before broader editing features.

2026-12-30 implementation: full-file SHA-256 revision exposed on page and MCP reads; guarded updates and UI saves use it, legacy expectMod remains supported, and missing guarded paths are conflicts even for UI Keep my version. An empty OS-advisory vault lock serializes cooperating Collector/MCP processes; prepared writes recheck bytes immediately before replacement. Database view acknowledgements and pending description saves are serialized too. Go regression tests cover unchanged timestamps with text/metadata/unknown-frontmatter edits, missing paths, valid touch/rename, final pre-replacement check, independent vault writers, and MCP revision validation. All 18 browser regression cases passed including 8 real two-process HTTP races (exactly one 200 and one 409 each) and delayed database-view/body persistence. Go tests (three runs), vet, syntax, formatting, Linux build and Windows/macOS stub cross-builds passed. External editors that ignore the OS lock are protected by optimistic recheck but not a distributed atomic lock; documented. Published as 505f400ff3e86e983a3f81ae0ee570c4c7f1d612; native Mac package tests also passed. GitHub CI run [52726641148](https://github.com/justinkadima/collector/actions/runs/52726641148) completed successfully on 2026-12-30.
