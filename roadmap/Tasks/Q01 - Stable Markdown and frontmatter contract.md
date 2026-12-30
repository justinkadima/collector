---
status: backlog
milestone: 1.0
priority: P0
rank: 26
id: Q01
depends: G09, R04, R06
---

## Acceptance criteria

- [ ] Publish an explicit v1 file-format contract, backward compatibility and migration policy.
- [ ] Round-trip fixtures preserve body, unknown frontmatter, links, events, database schema and attachments.
- [ ] Never store user text in hidden persistent caches; index can be regenerated and trash is retained.
- [ ] Test representative plain Markdown, external editors and existing Collector vaults.

## Evidence

Pending implementation and verification.

R06 follow-up: database `source:` is a known frontmatter path, separate from inline Markdown references. Companion-folder rename is covered; qualify standalone database-file moves and a database inside a relocated folder whose source is outside that folder, including implicit source and absolute-path settings. Preserve unrelated keys and detect conflicts.
