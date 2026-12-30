---
status: backlog
milestone: 0.8
priority: P0
rank: 9
id: R08
depends: R02, R03, R04, R06
---

## Acceptance criteria

- [ ] Cover interrupted saves, failed close/navigation, multi-window and MCP/UI contention.
- [ ] Test external edits, byte-identical sync touches and real metadata changes; no stale false Saved status.
- [ ] Document limits of browser/OS crash recovery without storing a hidden second copy of notes.
- [ ] Re-run the existing queue suite and new durability fixtures before the 0.8 gate.

## Evidence

Pending implementation and verification.

R02 browser discovery (2026-12-30): immediately recreating a just-deleted folder externally (with a new Markdown file inside) left the tree without the folder for over five seconds; a page reload recovered it. Investigate own-write suppression for folder paths in watcher applyExternalChanges, and test external delete/recreate separately. R02 has its own explicit tree/index refresh on restore.

Additional source-traced risk (not yet independently reproduced): a lone directory move-in event registers child watches but does not index Markdown already present; a directory removal removes only the exact path index key. Test root-event-only subtree move-in/out, including search, backlinks and calendar consistency before reload; preserve unrelated dirty editor text.
