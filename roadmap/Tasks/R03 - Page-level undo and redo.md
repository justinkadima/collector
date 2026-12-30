---
status: done
milestone: 0.8
priority: P0
rank: 5
id: R03
depends: BASE
---

## Acceptance criteria

- [x] Undo/redo text, block insertion/deletion/dragging, table edits and task changes across block focus.
- [x] Coalesce rapid typing; keep history bounded, scoped to the active editing session and in memory.
- [x] Do not undo writes from external tools or another page; reconcile conflict before a new write.
- [x] Test keyboard, save/undo/redo, navigation and external edits using the real browser.

## Evidence

Pending implementation and verification.

2026-12-30 implementation: bounded page-body history stores at most 100 prior/future snapshots and 16 MiB (UTF-16 estimate) in memory for the active page session. Typing in one block coalesces within 650 ms; structural changes, cell commits, checkbox changes and separate editing surfaces are individual actions. Ctrl/⌘+Z, Shift+Ctrl/⌘+Z and Ctrl+Y, page-menu controls, and historyUndo/historyRedo beforeinput route through the normal revision-guarded save queue. Native title/form undo remains independent. Pending table cells commit before page-wide history or navigation. Navigation, reload and conflicts clear prior snapshots; unresolved conflicts block history writes. No new persistent text copy, file format, or dependency.

Verification: deterministic Node tests cover focus/pause grouping, redo branching, empty/reset and count/byte limits. Eleven real Chromium cases passed: cross-block typing and persisted redo; undo during a real delayed-save acknowledgement (two successful revision-ordered PUTs); structural insertion; task toggle; focused cell edit; row insertion/column deletion; selected-block deletion; actual gutter drag; menu and cross-page session isolation; external reload and same-timestamp competing writer (409, independent bytes preserved); database description with Meta shortcut and a synthetic cancelable historyUndo beforeinput event. All 18 existing save-queue browser regressions and the trash browser fixture passed, plus Go tests (three runs), vet, format, JS syntax, Linux build, Windows/macOS cross-builds and Windows test compilation. Native Mac vault/index/MCP/server tests and Node history tests passed on the original tested implementation. A proposed extension to run Node and native platform unit tests in CI could not be pushed because the existing GitHub authorization lacks workflow scope. The unchanged CI definition is used for this commit; the reviewable extension is preserved in roadmap/qualification/ci-native-tests.patch and G08 tracks runtime Windows qualification. No authorization or workflow setting was changed. Published as ca7e501ba622c75d8c6cb2a4e6744eff07d639b7; native Mac package tests and Node history suite passed on the exact commit. GitHub CI [52729859650](https://github.com/justinkadima/collector/actions/runs/52729859650) completed successfully on 2026-12-30.
