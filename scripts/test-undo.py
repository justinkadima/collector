#!/usr/bin/env python3
"""Real Chromium page-history regressions; only disposable Markdown fixtures."""
import argparse
import asyncio
import os
from pathlib import Path
import subprocess
import tempfile

from playwright.async_api import async_playwright, expect

ORIGINAL = "Alpha\n\nBeta\n\n- [ ] Task\n\n| Column | Other |\n| --- | --- |\n| Cell | Value |\n"


async def check(browser, binary):
    with tempfile.TemporaryDirectory(prefix="collector-undo-") as directory:
        base = Path(directory)
        vault = base / "vault"
        vault.mkdir()
        source = vault / "A.md"
        source.write_text(ORIGINAL)
        other = vault / "B.md"
        other.write_text("Other page\n")
        (vault / "DB.md").write_text("---\ntype: database\nsource: Rows\nfields: status:select\nview: table\n---\n\nDatabase description\n")
        (vault / "Rows").mkdir()
        (vault / "Rows" / "Row.md").write_text("---\nstatus: todo\n---\n\nRow\n")
        env = {**os.environ, "HOME": str(base), "USERPROFILE": str(base),
               "APPDATA": str(base / "config"), "XDG_CONFIG_HOME": str(base / "config"),
               "COLLECTOR_NO_OPEN": "1", "COLLECTOR_BROWSER": "1"}
        proc = subprocess.Popen([str(binary), "-browser", "-w", str(vault), "-port", "0"],
                                env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        context = await browser.new_context(viewport={"width": 1200, "height": 900})
        errors = []
        try:
            line = await asyncio.wait_for(asyncio.to_thread(proc.stdout.readline), 8)
            assert line.startswith("collector running at "), line
            url = line.strip().split("collector running at ", 1)[1]
            page = await context.new_page()
            page.set_default_timeout(8000)
            page.on("pageerror", lambda err: errors.append(str(err)))
            await page.goto(url + "#A.md")
            await expect(page.locator("#preview").get_by_text("Alpha", exact=True)).to_be_visible()

            async def body():
                return await page.evaluate("collector.state.page.body")

            async def equal(want):
                await page.wait_for_function("want => collector.state.page.body === want", arg=want, timeout=8000)

            async def saved():
                await page.wait_for_function("!collector.state.dirty && !collector.state.saving && !collector.state.conflict", timeout=8000)

            async def edit(text, suffix):
                await page.locator("#page-meta").click()
                await page.locator("#preview").get_by_text(text, exact=True).click()
                await page.locator(".block-edit").press("End")
                await page.keyboard.type(suffix, delay=20)

            async def undo(want):
                await page.keyboard.press("Control+z")
                await equal(want)

            async def redo(want, key="Control+Shift+z"):
                await page.keyboard.press(key)
                await equal(want)

            initial = await body()
            await edit("Alpha", " one")
            first = await body()
            assert "Alpha one" in first
            await edit("Beta", " two")
            second = await body()
            assert "Beta two" in second
            await undo(first)
            await undo(initial)
            await redo(first)
            await redo(second, "Control+y")
            await saved()
            assert "Alpha one" in source.read_text() and "Beta two" in source.read_text()
            print("PASS typing across block focus, Ctrl-Z / Shift-Ctrl-Z / Ctrl-Y and persisted redo", flush=True)

            # Keep the actual first PUT committed but its response delayed.
            # Undo while that acknowledgement is outstanding must save a
            # second, revision-guarded generation instead of saying Saved.
            held, release = asyncio.Event(), asyncio.Event()
            delayed_statuses = []
            async def delayed(route):
                if route.request.method != "PUT":
                    await route.continue_()
                    return
                resp = await route.fetch()
                delayed_statuses.append(resp.status)
                if len(delayed_statuses) == 1:
                    held.set()
                    await asyncio.wait_for(release.wait(), 12)
                await route.fulfill(response=resp)
            await context.route("**/api/page", delayed)
            await edit("Beta two", " pending")
            await asyncio.wait_for(held.wait(), 8)
            assert "Beta two pending" in source.read_text()
            await undo(second)
            assert await page.evaluate("collector.state.saving && collector.state.dirty")
            await expect(page.locator("#save-state")).not_to_have_text("Saved")
            release.set()
            await saved()
            assert delayed_statuses == [200, 200], delayed_statuses
            assert "Beta two pending" not in source.read_text()
            await context.unroute("**/api/page", delayed)
            print("PASS undo while actual save acknowledgement is delayed", flush=True)

            # Splitting a paragraph is a structural edit, not a typing group.
            await page.locator("#page-meta").click()
            await page.locator("#preview").get_by_text("Alpha one", exact=True).click()
            await page.locator(".block-edit").press("End")
            await page.keyboard.press("Enter")
            split = await body()
            assert split != second
            await undo(second)
            await redo(split)
            await undo(second)
            await page.locator("#page-meta").click()
            print("PASS block insertion undo/redo", flush=True)

            # Task toggles are ordinary body changes.
            await page.locator("#preview input[data-task]").click()
            checked = await body()
            assert "[x]" in checked.lower()
            await undo(second)
            await redo(checked)
            await undo(second)
            print("PASS checkbox undo/redo", flush=True)

            # A cell is committed before the page history command, even when
            # the pointer remains inside the cell.
            await page.locator("#preview td").filter(has_text="Cell").click()
            cell = page.locator(".cell-editing")
            await cell.fill("Changed cell")
            await undo(second)
            cellbody = second.replace("| Cell |", "| Changed cell |")
            await redo(cellbody)
            await undo(second)
            print("PASS cell edit while focused, undo and redo", flush=True)

            # Table structure commands also share the page body's history.
            await page.locator("#preview td").filter(has_text="Cell").click(button="right")
            await page.get_by_role("button", name="Insert row below", exact=True).click()
            with_row = await body()
            assert with_row != second
            await undo(second)
            await redo(with_row)
            await undo(second)
            await page.locator("#preview th").filter(has_text="Other").click(button="right")
            await page.get_by_role("button", name="Delete column", exact=True).click()
            without_column = await body()
            assert without_column != second and "Other" not in without_column
            await undo(second)
            await redo(without_column)
            await undo(second)
            print("PASS table row insertion and column deletion undo/redo", flush=True)

            # Multi-block deletion uses the real selection gesture.
            await page.locator("#preview").get_by_text("Alpha one", exact=True).click()
            await page.locator("#preview").get_by_text("Beta two", exact=True).click(modifiers=["Shift"])
            await expect(page.locator(".block-selected")).to_have_count(2)
            await page.keyboard.press("Delete")
            deleted = await body()
            assert "Alpha one" not in deleted and "Beta two" not in deleted
            await undo(second)
            await redo(deleted)
            await undo(second)
            await page.locator("#page-meta").click()
            print("PASS selected block deletion undo/redo", flush=True)

            # Drag with Collector's actual gutter handle, not a model hook.
            alpha = page.locator("#preview").get_by_text("Alpha one", exact=True)
            beta = page.locator("#preview").get_by_text("Beta two", exact=True)
            await alpha.hover()
            grip = page.locator(".block-grip.on")
            await expect(grip).to_be_visible()
            g, b = await grip.bounding_box(), await beta.bounding_box()
            await page.mouse.move(g["x"] + g["width"]/2, g["y"] + g["height"]/2)
            await page.mouse.down()
            await page.mouse.move(b["x"] + 8, b["y"] + b["height"] + 5, steps=12)
            await page.mouse.up()
            moved = await body()
            assert moved != second and moved.index("Beta two") < moved.index("Alpha one"), moved
            await undo(second)
            await redo(moved)
            await undo(second)
            await saved()
            print("PASS real block drag undo/redo", flush=True)

            # Menu discoverability and session scope; returning to A does not
            # inherit B's history or the old A editing session.
            await page.locator("#page-menu").click()
            await expect(page.get_by_role("button", name="Undo page edit")).to_be_enabled()
            await page.get_by_role("button", name="Redo page edit").click()
            await equal(moved)
            await saved()
            await page.locator('.tree-row[data-path="B.md"]').click()
            await equal("Other page\n")
            await page.keyboard.press("Control+z")
            await equal("Other page\n")
            await page.locator('.tree-row[data-path="A.md"]').click()
            await equal(moved)
            await page.keyboard.press("Control+z")
            await equal(moved)
            await saved()
            assert other.read_text() == "Other page\n"
            print("PASS page menu and cross-page history isolation", flush=True)

            # An external edit is never part of a page-local undo history.
            await page.locator("#page-meta").click()
            raw = source.read_text()
            source.write_text(raw.replace("Alpha one", "External alpha"))
            external = moved.replace("Alpha one", "External alpha")
            await equal(external)
            await page.keyboard.press("Control+z")
            await equal(external)
            await edit("External alpha", " local")
            await saved()
            # Same-timestamp concurrent edit just as an undo is being saved.
            responses = []
            async def intercept(route):
                if route.request.method != "PUT" or responses:
                    await route.continue_()
                    return
                stamp = source.stat()
                source.write_text(source.read_text().replace("External alpha local", "Independent writer"))
                os.utime(source, ns=(stamp.st_atime_ns, stamp.st_mtime_ns))
                resp = await route.fetch()
                responses.append(resp.status)
                await route.fulfill(response=resp)
            await context.route("**/api/page", intercept)
            await undo(external)
            await expect(page.locator("#save-state")).to_have_text("Conflict", timeout=8000)
            assert responses == [409], responses
            assert "Independent writer" in source.read_text()
            await page.keyboard.press("Control+z")
            await equal(external)
            await page.get_by_role("button", name="Reload file").click()
            await page.wait_for_function("collector.state.page.body.includes('Independent writer')")
            external2 = await body()
            await page.keyboard.press("Control+z")
            await equal(external2)
            assert "Independent writer" in source.read_text() and not errors, errors
            print("PASS external reload and same-timestamp conflict cannot be undone or overwritten", flush=True)

            await context.unroute("**/api/page", intercept)
            await page.locator('.tree-row[data-path="DB.md"]').click()
            await expect(page.locator("#db-desc")).to_contain_text("Database description")
            db_initial = await body()
            await page.locator("#db-desc").click()
            desc = page.locator(".db-desc-input")
            await desc.press("End")
            await page.keyboard.type(" changed", delay=20)
            db_changed = await body()
            assert db_changed != db_initial
            # Native menu events use beforeinput; the keyboard path also
            # accepts the Mac-style Meta modifier.
            cancelled = await desc.evaluate("el => !el.dispatchEvent(new InputEvent('beforeinput', {inputType: 'historyUndo', cancelable: true, bubbles: true}))")
            assert cancelled, "native history input was not intercepted"
            await equal(db_initial)
            await redo(db_changed, "Meta+Shift+z")
            await saved()
            assert "changed" in (vault / "DB.md").read_text()
            assert not errors, errors
            print("PASS database-description history and native beforeinput/Meta shortcut", flush=True)
        finally:
            await context.close()
            proc.terminate()
            try:
                proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()


async def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    parser.add_argument("--chromium", type=Path)
    args = parser.parse_args()
    async with async_playwright() as playwright:
        options = {"headless": True}
        if args.chromium:
            options["executable_path"] = str(args.chromium.resolve(strict=True))
        browser = await playwright.chromium.launch(**options)
        try:
            await check(browser, args.binary.resolve(strict=True))
        finally:
            await browser.close()


if __name__ == "__main__":
    asyncio.run(main())
