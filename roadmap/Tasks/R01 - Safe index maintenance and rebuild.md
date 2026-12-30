---
status: ready
milestone: 0.8
priority: P0
rank: 2
id: R01
depends: BASE
---

## Acceptance criteria

- [ ] Document that the entire .collector directory is NOT disposable; only index.db and its SQLite sidecars are.
- [ ] Provide an explicit offline reindex command for a selected vault; preserve trash and attachments.
- [ ] Test that rebuilding reflects renamed/deleted/external pages and leaves all source/trash bytes untouched.
- [ ] Report corrupt-index errors and a safe manual recovery procedure, without silently deleting anything.

## Evidence

Pending implementation and verification.
