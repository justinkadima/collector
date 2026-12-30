# Contributing

Thanks for looking. This is a small program with one opinion, and the opinion is
in the README: **the files on disk are the truth, and the app is a window onto
them.** A change that stores your text anywhere else — a cache that outlives the
file, a block id, a sidecar index of attachments — will be turned down however
nice it looks.

## Getting it running

```sh
go build -o collector .
./collector -w /tmp/vault        # a folder of .md files, any folder
```

`/tmp/vault` can be an empty directory: the app will offer to create pages in
it. `-browser` serves the same UI over http instead of opening a window, and
works with `CGO_ENABLED=0` — that is how the Windows and no-cgo builds run.

The web assets are embedded with `//go:embed`, so **any edit under `web/` needs a
rebuild and a relaunch.** There is no dev server and no watch mode on purpose:
no build step means no build step to configure.

## Before you open a pull request

```sh
gofmt -l .          # must print nothing
go vet ./...
go test ./...
CGO_ENABLED=0 go build ./...          # the stub path must keep compiling
for f in web/*.js; do node --check "$f"; done
```

CI runs format, vet and tests on Linux and builds the platform matrix.
Native macOS and Windows runtime qualification requires separate evidence.

For changes to saves, the optional real-browser regression suite runs the
built executable with isolated temporary vaults; it never uses your own
workspace. It requires Python Playwright only for development:

```sh
python3 -m pip install playwright
python3 -m playwright install chromium
CGO_ENABLED=0 go build -o collector .
python3 scripts/test-save-queue.py ./collector
python3 scripts/test-trash.py ./collector
python3 scripts/test-undo.py ./collector
python3 scripts/test-links.py ./collector
python3 scripts/test-relocations.py ./collector
python3 scripts/test-durability.py ./collector
node scripts/test-history.mjs
node scripts/test-links.mjs
```

It exercises delayed acknowledgements, navigation, failed writes, title/icon
changes, renames, workspace switches and metadata conflicts. The trash suite
checks real folder/page deletion and restoration, collisions, legacy trash,
attachments, search and links. The page-history suite covers actual typing,
structural edits, cells, tasks, drag gestures, save acknowledgements, external
conflicts and session isolation. Link diagnostics exercises duplicate-title
selection, encoded paths, source navigation and qualified picker insertion.
Relocation tests cover user-approved link updates, active descendants,
attachment targets, exact revisions and an explicit discard. Durability
tests exercise real directory moves and recreation, two browser sessions,
real stdio MCP writes, a delayed acknowledgement after an external edit,
workspace isolation with identical bytes and canceled close after failure.
On Linux, with a real Chromium binary and Poppler's `pdfimages` and
`pdftotext` tools installed, run the attachment parity test:

```sh
python3 scripts/test-attachments.py ./collector --chromium /path/to/chrome-headless-shell
```

It checks actual local images/audio, bytes and native-open arguments (a
test-only viewer adapter), actual HTML/PDF exports, page-specific export,
and an upload response arriving after navigation.
Unit tests pin coalescing, storage bounds and link parsing/resolution. Use
`--chromium /path/to/chromium` to select an existing browser.

## How to send a change

- **One behaviour per commit.** The log is documentation; a commit message says
  what the program now does and why, not which files moved. Read `git log` before
  writing yours.
- **Say what breaks.** If a change touches the markdown grammar (frontmatter
  keys, the events fence, table cells), it touches people's files. Say so in the
  message, and make the parser accept what it used to accept.
- **Duplicated grammar is deliberate.** `internal/vault/events.go` and
  `web/markdown.js` both parse event lines; the Go test pins the grammar and the
  JS has to agree. Do not "unify" them into a round trip.
- **No new runtime dependencies in the UI.** `web/` is plain ES modules with no
  framework and no bundler, and it stays that way.
- **Go dependencies need a reason.** SQLite, fsnotify, the MCP SDK and the
  webview binding are the whole list.

## Reporting a bug

Include the app version (`collector -version`), your OS, and the smallest page
that shows the problem — paste the markdown, not a screenshot of it. If a file
was written wrong, the file is the bug report.

## License

Contributions are MIT, same as the project (see `LICENSE`).
