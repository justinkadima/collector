---
status: done
milestone: 0.8
priority: P0
rank: 2
id: R01
depends: BASE
---

## Acceptance criteria

- [x] Document that the entire .collector directory is NOT disposable; only index.db and its SQLite sidecars are.
- [x] Provide an explicit offline reindex command for a selected vault; preserve trash and attachments.
- [x] Test that rebuilding reflects renamed/deleted/external pages and leaves all source/trash bytes untouched.
- [x] Report corrupt-index errors and a safe manual recovery procedure, without silently deleting anything.

## Evidence

2026-12-30: added explicit `collector reindex -w /path/to/vault` offline command, safe cache-path checks, transactional rebuild and corrected recovery documentation. Index tests repeated three times; test cases cover stale/renamed/deleted/external files, preserved note/attachment/trash bytes, symlink refusal and corrupt-index preservation. Real binary smoke and SHA-256 comparisons passed; Go tests, vet, build and formatting passed. GitHub CI run 52725063190 passed on commit d40331247dd7ccf5522bb5dd9d229c503d0364dc. No actual vault was used.
