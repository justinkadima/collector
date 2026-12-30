---
status: backlog
milestone: 1.0
priority: P1
rank: 28
id: Q03
depends: G09
---

## Acceptance criteria

- [ ] Meaningful control names, visible focus, predictable Tab/Escape behavior and keyboard-accessible editing/search/database/calendar.
- [ ] Check contrast and zoom across light/dark themes and native/browser surfaces.
- [ ] Run accessibility checks and manual keyboard walkthrough of core workflows.

## Evidence

Pending implementation and verification.

R03 browser observation: clicking another rendered paragraph directly while the previous block editor was open sometimes closed the existing overlay without opening the second; explicit blur followed by click worked. Verify pointer focus transitions during keyboard/accessibility polishing and distinguish old behavior from the new history implementation.
