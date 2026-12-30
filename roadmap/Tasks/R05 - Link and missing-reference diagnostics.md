---
status: done
milestone: 0.8
priority: P1
rank: 6
id: R05
depends: R04
---

## Acceptance criteria

- [x] Distinguish unresolved and ambiguous wiki links; show candidates rather than silently choosing the wrong page.
- [x] Detect missing relative Markdown links and attachments.
- [x] Expose actionable diagnostic list/navigation, excluding intentionally external URLs.
- [x] Test duplicate titles, nested folders, escaped spaces, Unicode and absent targets.

## Evidence

Pending implementation and verification.

2026-12-30 implementation: a shared vault-side reference scanner preserves exact destination byte spans and body line numbers for future previewed rewrites; fenced/inline code and external URLs are excluded. Wiki title lookup returns all duplicate candidates; qualified paths resolve explicitly without basename fallback. The live API checks disk paths rather than choosing from a stale title cache, while the derived index resolves unambiguous backlinks transactionally after topology changes. The index adds a disposable link-kind column and rebuilds from Markdown, with no note migration. Workspace Link diagnostics scans saved Markdown and opens source lines or candidates without editing. Markdown links now resolve real relative paths (use wiki links for title lookup), including Unicode, angle/escaped spaces, encoded spaces, fragments and literal percent names. Root escape and symlink targets are refused; attachment serving also rejects symlinks. Duplicate-title picker/copy links are qualified. Browser and export attachment placeholders use the canonical resolved path; broader native-open/PDF/export parity remains R07.

Evidence: Go tests cover exact reference spans, duplicate root/nested titles and qualified paths, no basename fallback, encoded/escaped/Unicode and percent paths, local-only diagnostics, traversal, symlink targets, transactionally accurate backlinks after bulk rebuild/add/remove/edit, API auth and a live duplicate absent from the index. Node tests pin matching resolution and escaped rendered attributes. Four real Chromium cases passed: duplicate candidates and explicit selection; qualified and encoded/escaped/angle/ampersand navigation; six diagnostics with source navigation and unchanged Markdown; picker inserts qualified link and both Unicode/percent-encoded images load. All 18 save-queue, trash, and 11 undo/redo browser cases passed, plus Go tests (3 runs), vet, format, JS syntax, Node suites and Windows/macOS cross-builds. Final Go/link browser regression rerun after index optimization passed. Published e3dc8c3ccd89f977045797f3fd09267894691da8; exact native Mac package and Node tests passed. GitHub CI run [52731912173](https://github.com/justinkadima/collector/actions/runs/52731912173) completed successfully on 2026-12-30.
