---
status: ready
milestone: 0.8
priority: P0
rank: 4
id: R02
depends: R01
---

## Acceptance criteria

- [ ] Show deleted files/folders with original paths and deletion times.
- [ ] Restore whole folders and pages without overwriting a live path; require a new name or explicit choice if occupied.
- [ ] Reject traversal, symlinks and invalid trash IDs; never expose or purge unrelated vault contents.
- [ ] Refresh tree, links and search; cover Go, API and real-browser restoration in disposable vaults.

## Evidence

Pending implementation and verification. Existing Delete builds the destination from second-resolution UTC time plus the original relative path. Check and prevent repeat deletions of the same path within a second from replacing prior trash contents; test non-clobber allocation and restoration.
