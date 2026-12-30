---
status: done
milestone: 0.8
priority: P0
rank: 9
id: R08
depends: R02, R03, R04, R06
---

## Acceptance criteria

- [x] Cover interrupted saves, failed close/navigation, multi-window and MCP/UI contention.
- [x] Test external edits, byte-identical sync touches and real metadata changes; no stale false Saved status.
- [x] Document limits of browser/OS crash recovery without storing a hidden second copy of notes.
- [x] Re-run the existing queue suite and new durability fixtures before the 0.8 gate.

## Evidence

2026-12-30: root-only directory event against db2fbed failed with missing moved-in page. Reconciler now reads canonical subtree contents, compares complete-file identities, applies additions/removals/touches atomically to derived tables, preserves segment-boundary siblings and emits exact changed descendant paths. Recreated directories are not suppressed by an elapsed-time own-write marker. The watcher's in-memory last-seen stamps are independent of shared SQLite, so a separate MCP process updating the search index cannot conceal its actual external edit. No notes are stored in this map. Watch overflow rebuilds current watches and queues a root reconciliation; slow browser subscribers get a resync instead of silently dropped events. Local mutations are ordered with indexing; all other browser sessions receive explicit notifications, and the initiating tab checks external events arriving before a delayed save acknowledgement. Expected-workspace headers are checked against the captured vault; a different tab switching workspaces cannot write into a same-revision file in another vault. Failed workspace opens leave the original index/watcher working. Browser beforeunload warns without issuing an unmanaged save on canceled close; a real pagehide can make a best-effort guarded save. README explicitly documents browser, OS/power-loss and independent-writer limits; no persistent draft/history copy.

Verified: Go suite three passes, vet, gofmt, JS parse, Node history/link, native Linux watcher and deterministic root-only move-in/out test (search, backlinks, events, prefix siblings, immediate recreation), shared-index external change, slow subscriber resync and failed workspace-open test. Eight real Chromium/server/MCP durability workflows passed, repeatedly: clean second-window update, real stdio MCP with shared index, MCP change after commit/before delayed acknowledgement, populated directory in/out while unrelated dirty editor held, immediate folder recreation, stale concurrent tab rejection, identical-revision cross-workspace rejection and safe reopening, failed save and canceled actual close with no hidden PUT/no false Saved. Full save queue 18 (incl. eight cross-process races), trash, undo 11, links 4, relocation 4 and attachment 6 browser regressions passed; final workspace failure hardening additionally reran all eight durability scenarios and Go suite. Native Linux and cross-builds linux/arm64, darwin/arm64, darwin/amd64, windows/amd64 passed. Native Mac vault/index/MCP/server Go tests passed twice, including the actual populated-directory watcher test; Node suites passed on exact published 3c9f583e692215672edadda45f24ebd657767fbe. [CI 52737057607](https://github.com/justinkadima/collector/actions/runs/52737057607) completed successfully; Windows runtime qualification remains G08.
