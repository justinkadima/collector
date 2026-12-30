# Collector 1.0 roadmap

This is a living Kanban stored as Collector-native Markdown. From the repository root:

~~~sh
collector -w ./roadmap
~~~

Open **Collector 1.0** in the sidebar. The board groups task cards by status. On GitHub, browse [the task files](Tasks/) or [the board definition](Collector%201.0.md). This folder is a development vault, not a place for personal notes. No private vault is used in testing.

## Milestones

| Milestone | Focus |
|---|---|
| 0.7.6 | Completed save-queue/data-loss repair and release |
| 0.8 | Reliable edits, recovery, concurrent writes, portable links |
| 0.9 | Everyday productivity, search and databases |
| 1.0 | Stable file/MCP contracts, security, accessibility, performance and distribution |

P0 = required safety/release gate; P1 = planned 1.0 capability; P2 = optional. Dependencies are task IDs, not an instruction to bypass tests.

## Workflow

- **Ready**: dependencies are satisfied; the next highest-ranked required card is available.
- **In progress**: currently being developed; exactly one implementation workstream at a time.
- **Verify**: implementation committed and local tests passed; required CI/release evidence is pending.
- **Blocked**: a concrete dependency or unmet permission/decision prevents completion; record the blocker in the card.
- **Backlog**: planned, not yet dependency-ready.
- **Done**: acceptance criteria checked, concrete evidence recorded, and changes committed to GitHub. Mark release gates done only after the correct tag and release are independently verified.

The task files are the source of truth. Keep status current with small, tested changes and update card evidence in the same commit as a completed implementation where possible. Never replace unreviewed concurrent changes, force-push, create duplicate release tags, or use real user vaults for tests. Existing Markdown files are the source of truth: no hidden persistent text history, no proprietary database, no cloud or account requirement. Sync, plugins, complex relations and rollups are out of scope. A feature may be removed from required scope only with Justin's explicit decision.

The v1.0 milestone is an evidence gate, not a deadline or a version-number change alone. User-visible downloads, documentation and tested behavior must agree with the tag.
