---
status: done
milestone: 0.8
priority: P0
rank: 7
id: R06
depends: R04, R05
---

## Acceptance criteria

- [x] Offer a preview of affected links before rewriting other pages; no silent broad changes.
- [x] Preserve relative link targets across file/folder moves, frontmatter and unknown Markdown.
- [x] On conflicts, stop or report per-file failures without overwriting newer external edits.
- [x] Use disposable vault tests with cross-folder links, wiki aliases, attachments and competing writes.

## Evidence

Pending implementation and verification.

2026-12-30 implementation: successful path changes (title autosave, tree rename, page/folder drag) can produce an in-memory, one-shot 10-minute preview; it contains only affected literal references, expected full-file revisions and observed path identities, never copies of entire notes. The user reviews before/after destinations and explicitly approves or discards; no other Markdown is rewritten before approval. Unreviewed consecutive title renames combine with the immediate pre-move topology, including references written to an intermediate name; inconsistent/ambiguous meanings are reported for manual review. Explicit wiki targets retain aliases/fragments, relative links rebase source and destination including encoded attachments, and file bytes outside the exact destination spans (including CRLF, frontmatter/comments, unknown Markdown and code) remain unchanged. Preflight checks all source revisions and observed destination identities; one conflict aborts the whole preflight. Late filesystem failures are reported per file and checked immediately before replacement. Path moves use non-replacing OS moves, including case-collision allocation and folder self-move protection. Folder drags retain current descendant/editor context; a browser-reproduced pre-existing bug (drop helper returned boolean instead of target element) was fixed. Existing database companion-folder rename now reports its actual collision-suffixed path, updates the known source with a guarded revision, and acknowledges that exact returned page.

Verification: Go tests cover exact CRLF/custom frontmatter/attachment bytes, cross-folder links and aliases, prefix boundaries and ambiguous skips, conflicting same-mtime external changes with no writes, stale destination/replay, collision-safe page/folder and case-only moves, database companion collisions, consecutive title previews including an intermediate link, API auth/workspace, apply and replay. Four actual Chromium workflows passed: title rename previews before other-file changes; page drag keeps active editor and rebases encoded attachment only on approval; externally edited note aborts all planned writes; folder drag keeps current descendant and discard preserves unrelated pages/asset bytes. Full prior save queue (18), undo (11), trash and link (4) browser regressions passed alongside Go tests (three runs), vet, format, JS syntax, Node suites and Windows/macOS cross-builds. Published 3e5dd34f6ce3084efe1e5e920539e2e135293a7a; exact native Mac and Node tests passed. GitHub CI [52734411939](https://github.com/justinkadima/collector/actions/runs/52734411939) completed successfully on 2026-12-30.
