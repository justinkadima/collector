---
status: done
milestone: 0.8
priority: P1
rank: 8
id: R07
depends: R05, R06
---

## Acceptance criteria

- [x] Correctly resolve attachments with spaces, Unicode, literal percent characters and nested relative paths.
- [x] Rendering, native open and PDF/HTML export use equivalent resolution; remote links stay remote.
- [x] Do not rewrite or delete attachment bytes when moving pages; validate paths remain inside the vault.
- [x] Test all supported attachment variants and missing targets.

## Evidence

2026-12-30: attachment upload/picker storage streams complete bytes to a temporary file, then uses a non-replacing commit under the shared vault lock. Canonical path validation rejects traversal, aliases, hidden paths and symlinks; both native open and serving use the same resolver. Markdown segment encoding preserves literal percent sequences, Unicode, spaces, ampersands, fragments and parentheses. MIME/renderer classification now agrees for all supported image/audio/video variants (including Ogg); HTML embeds small assets, links large ones using escaped file URIs, and leaves remote links remote. Dropping a file whose response arrives after navigation preserves the attachment without adding it to the new page. Export from a different tree row targets that row and current-note export waits for acknowledged saves. Page/folder move tests verify existing attachment bytes remain intact. No format migration or runtime dependency.

PDF baseline on 3e5dd34: first detected Chromium wrapper failed with exit 127. The new exporter tries installed candidates with isolated profiles, bounded execution, temporary output and a fresh PDF signature check; it does not weaken Chromium sandbox options. Actual Chromium print fallback on Linux with the broken wrapper still present produced a PDF with embedded image (11,945 bytes); the final browser parity suite produced a real 11,685-byte PDF and verified embedded image and fixture text with pdfimages/pdftotext.

Verified cloud Linux: Go test ./... repeated three times, vet, formatting and JS parse, Node history/link suites including every supported renderer extension, canonical/missing/outside paths, exact HTTP bytes/MIME and HTML data for every recognized media type, large-file URI, eight concurrent HTTP uploads, twelve concurrent imports across two vault objects and interrupted-reader cleanup. Actual Chromium suite: two local images decode, silent WAV metadata loads, served bytes match, file-card native-open adapter receives exact canonical filename (no OS viewer launched), missing file never reaches adapter, HTML byte parity and remote link, other tree row export, actual PDF and late upload navigation. All four relocation, four link, trash, eleven undo and eighteen save-queue workflows (including eight cross-process races) passed. Linux native and cross-builds linux/arm64, darwin/arm64, darwin/amd64, windows/amd64 succeeded. Native Mac Go tests (vault/index/MCP/server) and Node history/link tests passed on the exact commit db2fbedc0f9bc3807f637703809adee137035280. GitHub CI [52735681303](https://github.com/justinkadima/collector/actions/runs/52735681303) completed successfully. No Windows runtime claim.
