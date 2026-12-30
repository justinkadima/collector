---
type: database
source: Tasks
fields: status:select, milestone:select, priority:select, rank:number, id:text, depends:text
options-status: ready, in-progress, verify, blocked, backlog, done
options-milestone: 0.7.6, 0.8, 0.9, 1.0
options-priority: P0, P1, P2
view: board
group-by: status
sort: rank
sort-dir: asc
---

# Collector 1.0 development Kanban

A trustworthy local-first Markdown workspace, equally usable by people and AI agents.

Open this page in Collector. Each card is an ordinary Markdown task file containing acceptance criteria, dependencies and evidence. See [[README]] for workflow and milestones.
