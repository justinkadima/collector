---
status: done
milestone: 0.8
priority: P0
rank: 4
id: R02
depends: R01
---

## Acceptance criteria

- [x] Show deleted files/folders with original paths and deletion times.
- [x] Restore whole folders and pages without overwriting a live path; require a new name or explicit choice if occupied.
- [x] Reject traversal, symlinks and invalid trash IDs; never expose or purge unrelated vault contents.
- [x] Refresh tree, links and search; cover Go, API and real-browser restoration in disposable vaults.

## Evidence

Pending implementation and verification. Existing Delete builds the destination from second-resolution UTC time plus the original relative path. Check and prevent repeat deletions of the same path within a second from replacing prior trash contents; test non-clobber allocation and restoration.

2026-12-30 implementation: the vault allocates a distinct timestamped bucket for each deletion; a small root-path marker distinguishes a deleted folder from its wrapper directories. Legacy timestamp-only buckets remain recoverable independently by file or folder. A restore moves the original bytes (including attachments and custom metadata), requires a non-replacing OS rename on Linux/macOS/Windows and never merges or overwrites an occupied destination. The API binds restore IDs to the listed workspace, rejects traversal, invalid identifiers, symlink ancestors and contents, and rebuilds derived search/backlinks after restoration. Workspace Trash dialog lists original paths/times, permits explicit alternate destinations, refreshes tree and link resolution, and exposes no purge. No note-content history or format migration. Cooperating writers share the existing vault lock; independently malicious filesystem changes are outside that lock.

Verification: Go cases cover 12 repeated deletions of one path, exact file/folder/attachment bytes, occupied and alternate paths, atomic no-replace, two concurrent vault writers, stale/malformed/unsafe IDs, legacy partial and whole-directory restoration, nested symlinks and API auth/workspace/search/backlink checks. Real Chromium regression performed actual UI deletions and folder collision/alternate restore, restored a page and legacy note, and verified bytes, tree, search, links/backlinks and Escape. The previous 18 save-queue regressions passed, alongside Go tests (3 runs), vet, format, JS syntax, Linux executable and Windows/macOS cross-builds. R08 records a separate pre-existing watcher issue discovered by the browser fixture. Published c0bd1d40eb7333bb86bd907f90f2b89ffdb60bb2; native Mac vault/index/MCP/server tests all passed. GitHub CI run [52728768328](https://github.com/justinkadima/collector/actions/runs/52728768328) completed successfully on 2026-12-30.
