# Collector

[![CI](https://github.com/justinkadima/collector/actions/workflows/ci.yml/badge.svg)](https://github.com/justinkadima/collector/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-3b3834.svg)](LICENSE)
[![Release](https://img.shields.io/github/v/release/justinkadima/collector?label=release&color=2383e2)](https://github.com/justinkadima/collector/releases/latest)

![Editing a bullet, a table cell, searching the vault, opening an event from the calendar — every one of those is a write to a .md file](docs/demo.gif)

A desktop notes app for markdown files — one folder you choose, no account, no
sync service, nothing in the cloud. Offline by default, and still yours if you
delete it.

Point it at a directory — a project, a journal, a folder of notes — and it gives
you a sidebar tree, a page view with icons, backlinks, databases, a calendar and
full-text search. Everything it shows is read from `.md` files on disk. When you
rename a page, the file is renamed. When you edit a page, the file is written. If
you delete the app, your notes are still there, unchanged.

- **One page, one `.md` file.** No database of your own words, no block ids, no
  sidecar metadata, nothing to export.
- **A single Go binary.** No account, no server of ours, no telemetry, and no
  build step in front of the UI.
- **The index is disposable.** Search lives in SQLite under `.collector/index.db`.
  Rebuild it with `collector reindex -w /path/to/vault`; never delete the whole
  `.collector/` directory, because it also holds your trash.

## Road to 1.0

The development [Kanban and release gates](roadmap/README.md) are ordinary
Markdown files; open the roadmap folder in Collector to view the board.

## Run it

If you would rather not have Go installed, [the latest
release](https://github.com/justinkadima/collector/releases/latest) has a macOS
`.app`, a Linux tarball and a Windows zip.

```sh
go install github.com/justinkadima/collector@latest

collector                 # opens the last workspace in a native window
collector -w ~/Notes      # or a specific folder
collector -browser        # run as a local web app instead of a window
```

Go 1.25 or newer. The native window is WebKit on macOS, GTK on Linux and WebView2
on Windows, through cgo. On Linux that wants the WebKitGTK 4.0 headers at build
time (`libwebkit2gtk-4.0-dev`, which Debian and Ubuntu 22.04 still have); newer
distros ship 4.1 only, where `CGO_ENABLED=0 go install
github.com/justinkadima/collector@latest` builds the same program and `-browser`
opens your default browser instead of a GTK window. From a checkout, `go build -o
collector .` does what `go install` does.

On macOS there is also a bundle, which is what Finder, the Dock, Spotlight and
the window's menu bar like best:

```
./scripts/bundle.sh           # dist/Collector.app
./scripts/bundle.sh --run     # …and open it
```

`./collector` on its own is already a normal app window; the bundle only adds
the things a loose executable cannot have — a name in the menu bar, an icon
Finder can read, and something double-clickable. The icon itself is one SVG
(`assets/icon.svg`): an ink tile, a page you own, and one block in the accent
blue. `scripts/icon.sh` turns it into `assets/collector.icns` (for the bundle) and
`assets/collector-512.png` (embedded in the binary, so the loose executable hands the
same drawing to `NSApplication` and the Dock tile matches). Both outputs are
checked in; the script only needs a Chromium when the drawing changes, because
QuickLook flattens SVG onto white and a matte would show up as a square around
the tile.

## The contract with your files

- **Markdown is the source of truth.** The app never keeps a copy of your text
  anywhere else.
- **One page = one `.md` file.** Nested folders in the vault become nested
  folders in the sidebar, hidden folders (`.git`, `.collector`) excluded.
- **The filename is the title.** Renaming a page renames the file; the title is
  never stored separately, so the tree can't drift away from what's on disk.
- **Metadata lives in frontmatter**, and only the keys that exist are written:

  ```markdown
  ---
  icon: 🚀
  tags: [projects, 2026]
  pinned: true
  ---
  ```

  `created` and `updated` are added on first write and maintained afterwards.
  Strip everything between the fences and the page is plain markdown again.
- **Index is disposable.** Search, backlinks and the page list come from
  `<vault>/.collector/index.db` (SQLite + FTS5). Rebuild the index, not the
  metadata directory. The `.collector/trash/` directory contains your deleted
  files and is not a disposable cache.
- **Delete is a move, not an unlink.** Removed pages and folders go to
  `<vault>/.collector/trash/<timestamp>-<unique>/`. Open **Trash…** in the
  workspace menu to see original paths and deletion times and restore pages
  or whole folders (including attachments). If a live path is occupied,
  choose another path; Collector never merges or replaces it. Older timestamp
  buckets also remain recoverable; because they did not record the exact
  deletion root, both their directories and files can be selected. There is
  no automatic purge. Do not remove these buckets when rebuilding the index.
  Symlinks and unsafe paths are refused; restore requires filesystem support
  for a non-replacing move.
- **Attachments are ordinary files** in `<vault>/attachments/`, referenced by a
  page-relative markdown link. The app copies a file in once and never again;
  delete the link and the file is still yours to keep or delete.

## Safe index maintenance

Close Collector and any MCP server using the selected vault, then run:

~~~sh
collector reindex -w /path/to/vault
~~~

This refreshes the derived search tables in a transaction and reports the number
of indexed pages. It does not rewrite notes, attachments or trash, or change
your last-used workspace. The explicit vault path is required.

If the SQLite index itself is corrupt and cannot open, close all processes
using the vault and move **only** `.collector/index.db`, `index.db-wal`, and
`index.db-shm` (if present) together to a backup folder outside the vault.
Then run the command again. Keep the entire trash directory and every other
file. Never remove the whole `.collector/` folder to rebuild search.

## Save and crash-recovery limits

Wait for **Saved** before closing a window or stopping Collector. The app
checks complete-file revisions and serializes cooperating Collector/MCP
writes; a conflicting writer never silently replaces your newer draft.
A second browser window or a real external write is checked against the
last acknowledged revision, and a tab whose workspace changed elsewhere
must reopen its original workspace before editing it. Populated directory
moves and recreation are reconciled with search, links and the calendar.

Browser close warnings and best-effort background saves are not guarantees:
the OS can terminate a process, an unsent draft may be lost, and an abrupt
power failure can lose writes not yet flushed by the filesystem. Collector
uses same-directory temporary writes and rename, not an independent persistent
copy of every draft, and does not promise power-loss durability or recovery
of unacknowledged typing. A canceled close leaves the editor and its draft
open. Keep backups of the Markdown vault; the SQLite search index is
disposable and contains no independent recovery history.

## What it does

- Sidebar tree with inline rename, drag-to-move for pages and folders, new
  page/folder, trash. A collision receives a distinct unused path; an existing
  file/folder is never replaced.
- Page-body undo/redo across blocks, table cells, drags and tasks: Ctrl/⌘+Z,
  Ctrl/⌘+Shift+Z (also Ctrl+Y), or the page menu. Rapid typing is grouped.
  History is limited to 100 edits and 16 MiB of prior/future text in memory,
  scoped to the current page editing session; it resets on navigation, disk
  reload, or a content conflict. It does not undo metadata, external writes,
  or delete attachment files when undoing their links.
- **The page is the editor.** There is no read mode and no write mode: click a
  block and it becomes a text field laid exactly over it — same font, same size,
  same place — with its markdown markers (`## `, `- `, the fences) hidden while
  you type and put back when you leave. The file never changes shape: you are
  editing that line of the `.md`, and the textarea is the block you clicked. It
  stays on its block even when the page above it reflows — an image finishing its
  decode, a window resize — so it never drifts off to the wrong place.
- **Blocks are the unit.** `Enter` splits at the caret and carries the marker
  over — a bullet stays a bullet, an ordered list counts up, a heading becomes a
  heading again. `Enter` on an empty bullet or heading *ends* the structure
  instead of adding another empty one, so leaving a list is one keypress.
  `Backspace` at the start of a bullet whose neighbour isn't a bullet drops the
  marker rather than gluing the text onto the paragraph above; `Backspace` after
  the first character merges the block into the one above. `↑`/`↓` at the top and
  bottom line walk to the neighbouring block, `Tab`/`Shift-Tab` indent.
- **Whole blocks can be selected and cut.** `Shift`-click another block, drag
  across blocks, or `Shift`-`↑`/`↓` from the edge of the block you are editing to
  wash a run of blocks, then `Delete`/`Backspace` removes exactly those lines
  from the file, or just start typing to replace the run. `Esc` drops the
  selection. Inside one block, ordinary text selection still applies.
  `Backspace` at the start of a block whose neighbour above is an object — a
  table, a divider, media, a code fence — marks that object instead of writing
  into it, and the next `Backspace` deletes it.
- **Blocks can be dragged into a different order.** Hover a block and a six-dot
  handle appears in the gutter; drag it up or down and a line shows where the
  block will land. The block moves as its source lines — a heading stays a
  heading, a table keeps its rows, a list item takes its indented children — and
  a single blank line is left between whatever ends up adjoining. Dropping the
  handle of a block inside a selection moves the whole selection. Dragging to
  the edge of the window scrolls the page. A table is grabbed from the gutter,
  not from its own edge: there the handles belong to its rows and columns.
- Autosave uses a SHA-256 content revision of the complete Markdown file,
  including frontmatter, not only its modification time. A stale revision or
  missing file is a conflict; newer edits stay in the editor instead of being
  overwritten or silently recreating a moved or deleted file.
- `[[Wiki links]]` resolve by unique page name or by vault-qualified path,
  and every page shows its backlinks. Duplicate titles are marked ambiguous
  and clicking one offers the actual candidate paths instead of choosing
  silently. Use `[[Folder/Page.md|Page]]` or `[[./Page.md|Page]]` for an
  explicit root path.
- **Link diagnostics…** in the workspace menu scans saved Markdown for
  missing, ambiguous and invalid local references; open the source or a
  candidate from the result. Relative Markdown links are actual page-relative
  paths, not implicit wiki titles. Use `[[Page]]` for title lookup. The scan
  excludes external URLs and code examples, recognizes encoded or escaped
  spaces, Unicode and literal percent names, and refuses unsafe paths or
  symlink targets. It never edits a note.
- Renaming or moving a page/folder offers **Review links** in the toolbar,
  with before/after reference destinations by source note and line. The path
  move happens first; select **Update links** to repair affected references
  or **Keep links unchanged** to discard the preview. Relative page and
  attachment targets are rebased, exact wiki paths preserve aliases and
  heading fragments, and ambiguous original links are skipped. The preview
  is session-only (expires after 10 minutes); subsequent renames supersede
  the earlier preview. Each source is checked by its full-file revision
  before any writes. A stale source cancels the batch, and late independent
  filesystem conflicts are reported per file. No unapproved note changes,
  frontmatter reserialization, attachment rewrites, or hidden history.
- Typing `[[` opens a page browser at the caret: every
  page listed by icon and title, most recent first, with its folder on the right.
  Keep typing to filter (prefix, substring, then subsequence — `[[sprn` finds
  "Sprint notes"), `↑`/`↓`/`Tab` to move, `Enter` or a click to insert
  `[[Page title]]` (or a qualified target when titles collide), `Esc` to back
  out and leave the `[[` alone. `/link` opens the
  same picker.
- `⌘P` searches everything (SQLite FTS5) with highlighted snippets, or creates a
  page when nothing matches.
- `/` at the start of a line inserts text, headings, lists, to-dos, quotes,
  callouts, code, dividers, tables. `/text` is a plain text block: the line
  breaks you type or paste stay inside it, so a long note or a document pasted
  from somewhere else is one block rather than one block per line. An empty line
  still ends it — that is what an empty line means in markdown, and it is why
  the file stays readable in any other editor.
- A markdown table renders as an even grid with hairline borders, and its cells
  edit in place: click one, type, and the text is spliced back into the row of
  the `.md` file. `Enter` saves and drops a row, `Tab`/`Shift-Tab` save and move
  across, `Esc` saves and puts a paragraph under the table (`Shift`-`Esc`
  throws the edit away), clicking away saves. `/table` drops in a 3×3 skeleton
  with the first cell selected, and a blank line above and below it — a table
  can't interrupt a paragraph in ordinary markdown, and a table is the one block
  you can't press `Enter` out of, so the line to write on is already there.
  Clicking empty paper always writes where you clicked: between two blocks it
  opens (or makes) the line at that height, under the last block it grows the
  page.
- Tables have their own menus for rows and columns, and one of them is how you
  delete a table. Hover a row for an ellipsis at its left, or right-click a
  cell: insert row above/below, duplicate row, clear contents, delete row. Hover
  a column header for an ellipsis above it, or right-click the header cell:
  insert column left/right, clear contents, delete column. Both end with
  **Delete table** — the row's menu and the column's menu can each remove the
  whole table, so getting rid of one never depends on remembering a gesture.
  Both are filtered by a "Search actions…" box, and both rewrite the markdown
  rows in place — a table is just text.
- **Attachments, one syntax.** `/image`, `/video`, `/audio` and `/file` open the
  native file picker, copy the file into `<vault>/attachments/`, and drop a
  page-relative markdown link at the caret: `![screenshot](../attachments/screenshot.png)`.
  Dropping files on the page does the same thing. The extension decides how it
  renders — a video gets a player, an mp3 gets audio controls, a PDF gets a file
  card — so nothing but the extension and the path is stored, and the link still
  resolves in any other editor. Names are slugified and never overwritten
  (`shot.png`, `shot-2.png`). Existing attachment paths containing spaces,
  Unicode or literal percent characters remain supported; the same relative
  resolution is used in preview, native open and HTML/PDF export. Imported
  files are committed only after copying their complete bytes. If you switch
  pages while a file is being imported, its bytes stay in the original
  workspace and Collector does not add a link to the new note. HTML embeds
  small files (up to 8 MiB) and links larger ones by absolute file URI; PDF
  requires a working Chromium-family browser for automatic printing. Local
  symlink paths and references outside the vault are refused.
- **A lone link is a bookmark card.** `/bookmark` asks for a URL, fetches the
  title once on the server, and writes `[Title](https://…)` on its own line —
  plain markdown that happens to render as a card. A pasted `https://…` line
  does the same.
- **Code blocks stay fences.** Fenced code renders with a header bar showing the
  language and a Copy button; click the language to change it, which rewrites
  that one fence line. Highlighting is a small built-in tokenizer — no
  dependency, and an unknown language is just escaped.
- **One event, one block.** An ```events fence holds one event:

  ```events
  2026-11-24 09:30 Design review
  Bring the deck.
  Agenda: pricing and hiring
  ```

  The first line is the event — a day, an optional time (or a range,
  `14:00-15:00`), and a title; leave the time out and the event is all day.
  Everything after it that is not another event is the **description**: prose,
  in as many lines and paragraphs as you like, for the notes the meeting will
  need. The block says *Event* on top, the row reads day · time · title, and
  the description sits under the title. Nothing else stores the event: a fence
  is an ordinary code block, so the file reads fine in vim or any other editor, and
  deleting the index loses nothing. `/events` starts one, dated today.
  A fence with several event lines is what an older page (or a hand-written
  one) looks like; it still renders as a list, and works the same way.
- **Four fields, editable where they are read.** Click the day for a date
  field, the time for start and end (empty means all day), the title to type
  over it, the description for a small multiline field that keeps its own line
  breaks (`Enter` is a new line, `Esc` leaves it as it was, clicking away
  writes it). The `⋯` on a block sets a time, makes it all day, renames the
  event, opens its description, duplicates the event as a new block below, or
  deletes it — and deleting the only event in a block takes the block with it.
  Every one of those is a splice of source lines: setting a time rewrites that
  one line from the parsed event, the description is the lines between this
  event and the next, so nothing is stored anywhere else and nothing can drift.
  The **calendar shows the title**, never the description — a note about the
  meeting is not what a month grid is for.
- **The calendar is a column, not a window.** The toolbar's calendar opens a
  month on the right; the page keeps its width while you read it. Days with
  events carry dots (a faint one for an all-day event), the selected day lists
  its events underneath, and clicking one opens the page scrolled to the line
  that defines it. The `+` on a day asks for a time and then writes a new
  block — one event, dated that day, its title already selected, so you type
  the name and nothing else. With no page open it opens your "Calendar"
  page, or makes one.
- Live file watching via SSE: an edit from another editor arrives without a
  reload while you are reading, and as a question — **Reload file** or **Keep my
  version** — while you are writing. The page is never pulled out from under a
  caret.
- **A file rewritten with the bytes it already had is a touch, not a change.**
  Its stamp moves and the page does not, so the background sync of a vault on
  iCloud or Dropbox cannot turn into a conflict on the sentence you are in the
  middle of. Only bytes that differ are news.
- Light/dark theme, resizable and collapsible sidebar, both remembered.
- Databases: table, board and list views over a folder of pages (below).
- **The same vault over MCP**, so an agent can search and edit your notes
  (below): `collector mcp -w ~/Notes`.

## Databases

A database is a page. There is no second store: the page's frontmatter is the
schema, and every row is an ordinary markdown file whose frontmatter keys are
its cells. Edit a cell and the file changes; edit the file in vim and the cell
changes.

```markdown
---
type: database
source: Tasks            # folder of rows, relative to this page
fields: status:select, due:date, done:checkbox
options-status: todo, doing, done
view: board
group-by: status
sort: due
filter: status != done
---

Where the work lives.
```

- **A database looks like one.** `type: database` is the whole trick: the sidebar,
  the page header and the `[[` picker draw a database glyph for it, and nothing
  icon-shaped is written into the file. Set `icon:` in the frontmatter (or click
  the icon) to override that with an emoji, like any page.
- **Rows are files.** `source: Tasks` on `Tasks.md` points at the sibling folder
  `Tasks/`; each `.md` in it is one row, titled by its filename. Renaming the
  database page renames that folder with it.
- **Fields are inferred.** A key that appears in the frontmatter of any row is
  a column; `fields:` pins the type (`text`, `number`, `date`, `select`,
  `checkbox`) and the order. Unpinned keys are typed by looking at the values.
- **`options-<key>` holds select choices**, so a new option is just a comma.
- **Views are a line of frontmatter.** `view: table | board | list`,
  `group-by`, `sort` + `sort-dir`, `filter`. Switching the view in the UI
  rewrites that line — that's the whole persistence layer.
- **The filter language is one clause** — `key op value` with `=`, `!=`, `~`,
  `>`, `<`, `>=`, `<=`. An unparseable filter is ignored rather than blanking
  the view.
- **The page body is the database's description**, rendered above the view and
  edited by clicking it.
- **Delete a row and the file goes to `.collector/trash/`**, never away.
- **Cells edit in place.** Click a cell and it becomes an input: `Enter` saves
  and drops a row, `Tab` saves and moves right, `Esc` puts the old value back,
  clicking elsewhere saves. Arrow keys walk the grid, typing on a cell replaces
  its value, `Delete` clears it, `Enter` on the last row adds a new one. Select
  and date columns open a picker instead — type to filter options, `Enter` to
  pick, or type a value that doesn't exist yet to add it.
- **The `⋯` on a column header** (or right-click, or `alt`-click) renames the
  property, changes its type, or removes it.

## Agents: the MCP server

`collector mcp -w ~/Notes` speaks the Model Context Protocol on stdin/stdout, so an
agent — Claude Desktop, Claude Code, anything MCP-capable — can search, read and
write the same vault you have open. Same files, same frontmatter, no second
store: a tool call is a normal page write, and the app's file watcher picks it up
in about a second.

| Tool | What it's for |
| --- | --- |
| `vault_info` | vault path, page count, recently edited — the orienting call |
| `search_pages` | FTS over titles and bodies, with `«highlighted»` snippets |
| `list_pages` | flat listing, optionally confined to a folder |
| `read_page` | frontmatter fields, body, backlinks, and `modTime` |
| `create_page` | new page from a title (+ optional body, icon, folder) |
| `append_to_page` | add markdown at the end — cannot overwrite |
| `update_page` | replace body and/or title, icon, tags |
| `delete_page` | move to `.collector/trash/` |
| `query_database` | a database page as typed fields and rows |

Two things keep agents honest, both borrowed from the app itself:

- **`read_page` returns `revision` (SHA-256 of the complete file).** Pass it
  to `update_page` to reject a changed or missing file, even if the modification
  timestamp is unchanged. The older `modTime` parameter is still accepted
  when no revision is supplied; it has millisecond granularity, so revision
  is preferred. A mutation without either precondition remains compatible with
  older clients, but still checks the content read during that operation.
- **Appending is the default way to add text.** `append_to_page` re-reads and
  retries on revision contention, preserving existing text.

Delete never unlinks, paths are vault-relative (`Projects/Roadmap.md`), and the
index is rebuilt on startup — the vault may have changed while nothing was
watching it, and search should not lie.

Collector instances and MCP servers on the same local filesystem serialize
mutations with an OS advisory lock on an empty `.collector/write.lock` file.
It contains no note content and must not be removed while a process is using
the vault. The UI sends `expectRevision` (preferred) with each page save;
`expectMod` remains a legacy precondition. The explicit Keep my version
action can overwrite a changed existing page, but does not recreate a removed
path. Before an atomic file replacement the app checks the original bytes again.
External editors and sync clients do not take Collector's lock, so this is
optimistic protection, not a distributed lock or a guarantee against an edit
that lands in the final filesystem-operation window.

Point a client at it:

```json
{
  "mcpServers": {
    "collector": {
      "command": "/Users/you/bin/collector",
      "args": ["mcp", "-w", "/Users/you/Notes"]
    }
  }
}
```

That is `~/Library/Application Support/Claude/claude_desktop_config.json` for
Claude Desktop, `.mcp.json` in a project for Claude Code. `-w` falls back to the
last workspace you opened in the app. stdout is the protocol channel, so
diagnostics go to stderr; add `-log` to see what it's serving.

## Shortcuts

| Key | Action |
| --- | --- |
| `⌘P` | Search / create |
| `⌘N` | New page (or a new row, inside a database) |
| `Esc` | Drop a block selection |
| `⌘\` | Show/hide sidebar |
| `⌘S` | Save now |
| `Esc` | Close menu / palette |

## Layout

```
main.go                 flags, embedded web assets, window or browser
internal/config         app settings (last workspace, theme) — never vault data
internal/vault          the filesystem: read/parse/write/move/delete + frontmatter
internal/index          SQLite FTS5 index, backlinks, snippets (rebuildable)
internal/server         HTTP API + SSE file watcher
internal/mcpsrv         the same vault over MCP, for agents (collector mcp)
internal/app            native window (webview_go) and stub for CGO-less builds
web/                    the UI: no framework, no build step, ES modules
```

`scripts/` holds the two macOS chores: `icon.sh` (SVG → PNG + ICNS) and
`bundle.sh` (build → `dist/Collector.app`).

The API is small and local: bootstrap, tree, page read/write (with `expectRevision` or legacy `expectMod`
for conflicts), rename, move, delete, search, resolve, database read/view/cell
writes, attachment copy/upload, bookmark title lookup, export, the agenda (a
date range of events, read out of the fences), and a change stream. Every request carries a random per-run token, which is injected into the
page. The MCP server in `internal/mcpsrv` is a second door onto the same code:
it opens the vault directly instead of going through HTTP, and is the only part
of the program that expects a client other than the UI.

## Not in scope

Sync, accounts, block ids or nesting containers, rollups, relations between
databases, plugins, and calendars that live elsewhere: events are yours, in your
files, and importing Google Calendar is a different program's job. A block here is a line with a source range, not an object in
a sidecar store — which is exactly why the file stays editable in vim.
The point is a good desktop client for a folder of markdown, and the file format
is the promise.

## License

MIT — see [LICENSE](LICENSE). The code is yours to use; the files it writes are
yours already.
