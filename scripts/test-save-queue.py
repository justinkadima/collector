#!/usr/bin/env python3
"""Browser regression checks against a built Collector, using only temporary vaults.

Install Python Playwright and its Chromium once for development, then run:
    python scripts/test-save-queue.py ./collector

Pass --chromium /path/to/chromium to use a separately installed browser.
No browser dependency is shipped with Collector.
"""
import argparse
import asyncio
import json
import os
from pathlib import Path
import re
import subprocess
import tempfile
import time
from urllib.parse import urlsplit, parse_qs

from playwright.async_api import async_playwright


CASES = (
    "single",
    "fast",
    "queued",
    "navigate",
    "navigate-latest",
    "navigate-during-get",
    "workspace",
    "rejected",
    "create",
    "title",
    "rename",
    "icon",
    "quiet-touch",
    "metadata-conflict",
    "same-timestamp",
    "removed",
    "cross-process",
    "database-view",
)


async def check(browser, binary, case):
    with tempfile.TemporaryDirectory(prefix=f"collector-save-{case}-") as directory:
        base = Path(directory)
        vault = base / "vault"
        vault.mkdir()
        original = "---\nicon: old\ntags: [old]\n---\n\nOriginal A\n"
        if case == "database-view":
            original = "---\ntype: database\nsource: Rows\nfields: status:select\noptions-status: todo, done\nview: table\n---\n\nOriginal A\n"
            (vault / "Rows").mkdir()
            (vault / "Rows" / "Row.md").write_text("---\nstatus: todo\n---\n\nRow\n", encoding="utf-8")
        source = vault / "A.md"
        source.write_text(original, encoding="utf-8")
        for name in ("B", "C"):
            (vault / f"{name}.md").write_text(f"Original {name}\n", encoding="utf-8")
        env = {
            **os.environ,
            "HOME": str(base),
            "USERPROFILE": str(base),
            "APPDATA": str(base / "config"),
            "XDG_CONFIG_HOME": str(base / "config"),
            "COLLECTOR_NO_OPEN": "1",
            "COLLECTOR_BROWSER": "1",
        }
        process = subprocess.Popen(
            [str(binary), "-browser", "-w", str(vault), "-port", "0"],
            env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
        )
        other = base / "other-vault"
        other.mkdir()
        (other / "X.md").write_text("Original X\n", encoding="utf-8")
        context = await browser.new_context()
        writes, responses, errors = [], [], []
        first_ready = asyncio.Event()
        release = asyncio.Event()
        get_ready = asyncio.Event()
        get_release = asyncio.Event()
        delayed = case in {"queued", "navigate", "navigate-latest", "workspace", "create", "title", "rename", "icon"}
        try:
            line = await asyncio.wait_for(asyncio.to_thread(process.stdout.readline), 8)
            assert line.startswith("collector running at "), line
            url = line.strip().split("collector running at ", 1)[1]

            async def intercept(route):
                if route.request.method != "PUT":
                    if case == "navigate-during-get" and route.request.method == "GET" and "path=B.md" in route.request.url and not get_ready.is_set():
                        response = await route.fetch()
                        get_ready.set()
                        await asyncio.wait_for(get_release.wait(), 12)
                        await route.fulfill(response=response)
                    else:
                        await route.continue_()
                    return
                payload = route.request.post_data_json
                writes.append(payload)
                first = len(writes) == 1
                if first and case == "rejected":
                    responses.append(500)
                    first_ready.set()
                    await route.fulfill(
                        status=500, content_type="application/json",
                        body=json.dumps({"error": "Synthetic save failure"}),
                    )
                    return
                if first and case in {"quiet-touch", "metadata-conflict", "same-timestamp"}:
                    if case == "metadata-conflict":
                        source.write_text(original.replace("icon: old", "icon: external").replace("tags: [old]", "tags: [external]"), encoding="utf-8")
                    elif case == "same-timestamp":
                        # Unknown frontmatter is not in the editor's visible
                        # metadata; preserve it even when mtime does not move.
                        stamp = source.stat()
                        source.write_text(original.replace("tags: [old]", "tags: [old]\ncustom: external"), encoding="utf-8")
                        os.utime(source, ns=(stamp.st_atime_ns, stamp.st_mtime_ns))
                    if case != "same-timestamp":
                        stamp = time.time() + 2
                        os.utime(source, (stamp, stamp))
                if first and case == "removed":
                    source.unlink()
                response = await route.fetch()
                responses.append(response.status)
                if first:
                    first_ready.set()
                    if delayed:
                        # The server has really persisted this request. Hold
                        # just the acknowledgement before delivering it.
                        await asyncio.wait_for(release.wait(), 12)
                await route.fulfill(response=response)

            await context.route(re.compile(r"/api/page(?:\?.*)?$"), intercept)
            if case == "database-view":
                async def intercept_view(route):
                    if route.request.method != "POST":
                        await route.continue_()
                        return
                    assert route.request.post_data_json["expectRevision"]
                    response = await route.fetch()
                    assert response.status == 200
                    first_ready.set()
                    await asyncio.wait_for(release.wait(), 12)
                    await route.fulfill(response=response)
                await context.route(re.compile(r"/api/db(?:\?.*)?$"), intercept_view)
            if case == "workspace":
                # Replace only the native folder picker, not the real workspace
                # API. This simulates choosing another disposable vault.
                async def pick(route):
                    await route.fulfill(status=200, content_type="application/json",
                                        body=json.dumps({"path": str(other), "cancelled": False}))
                await context.route("**/api/workspace/pick", pick)
            page = await context.new_page()
            page.on("pageerror", lambda error: errors.append(str(error)))
            await page.goto(url + "#A.md")
            title = page.locator("#page-title")
            badge = page.locator("#save-state")
            buffer = page.locator("#editor")
            original_view = page.locator("#preview").get_by_text("Original A", exact=True)
            if case == "database-view":
                await page.locator('button[data-view="board"]').wait_for(timeout=8000)
                await page.locator('button[data-view="board"]').click()
                await asyncio.wait_for(first_ready.wait(), 8)
                # The view is already on disk but its acknowledgement is
                # delayed. Edit the description while that mutation is pending.
                await page.locator("#db-desc").click()
                await page.locator("#db-desc textarea").fill("New description")
                await asyncio.sleep(1.05)
                assert not writes, writes
                release.set()
                await page.wait_for_function("document.querySelector('#save-state').textContent==='Saved'", timeout=8000)
                await page.locator(".db-board").wait_for(timeout=8000)
                disk = source.read_text(encoding="utf-8")
                assert "view: board" in disk and "New description" in disk, disk
                assert responses == [200], responses
                assert not errors, errors
                print(f"PASS {case}: view and body both persisted", flush=True)
                return
            await original_view.wait_for(timeout=8000)

            if case == "cross-process":
                # Run a second real Collector process against the same
                # disposable vault and race writes with a shared revision.
                second_env = {**env, "XDG_CONFIG_HOME": str(base / "second-config"),
                              "APPDATA": str(base / "second-config")}
                second = subprocess.Popen(
                    [str(binary), "-browser", "-w", str(vault), "-port", "0"],
                    env=second_env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True,
                )
                try:
                    second_line = await asyncio.wait_for(asyncio.to_thread(second.stdout.readline), 8)
                    assert second_line.startswith("collector running at "), second_line
                    second_url = second_line.strip().split("collector running at ", 1)[1]
                    def endpoint(launch_url):
                        parts = urlsplit(launch_url)
                        return f"{parts.scheme}://{parts.netloc}/api/page", {"X-Collector-Token": parse_qs(parts.query)["t"][0]}
                    api1, headers1 = endpoint(url)
                    api2, headers2 = endpoint(second_url)
                    for n in range(8):
                        response = await context.request.get(api1 + "?path=A.md", headers=headers1)
                        current = (await response.json())["page"]
                        assert len(current["revision"]) == 64
                        common = {"path": "A.md", "title": "A", "icon": current.get("icon") or "",
                                  "tags": current.get("tags") or [], "expectRevision": current["revision"],
                                  "requireExisting": True}
                        first, other_write = await asyncio.gather(
                            context.request.put(api1, headers=headers1, data={**common, "body": f"round {n} first"}),
                            context.request.put(api2, headers=headers2, data={**common, "body": f"round {n} second"}),
                        )
                        assert sorted((first.status, other_write.status)) == [200, 409], (first.status, other_write.status)
                        winner = first if first.status == 200 else other_write
                        winner_body = (await winner.json())["page"]["body"]
                        assert winner_body in source.read_text(encoding="utf-8")
                    print(f"PASS {case}: 8 real races, each 200/409", flush=True)
                    return
                finally:
                    second.terminate()
                    try:
                        second.wait(timeout=5)
                    except subprocess.TimeoutExpired:
                        second.kill()
                        second.wait()

            async def saved():
                await page.wait_for_function("document.querySelector('#save-state').textContent==='Saved'", timeout=8000)

            async def open_tree(name):
                await page.locator(f'.tree-row[data-path="{name}.md"]').click()

            async def opened(name):
                await page.wait_for_function("(name) => document.querySelector('#page-title').textContent===name", arg=name, timeout=8000)

            if case == "rename":
                await title.fill("First name")
            else:
                await original_view.click()
                await page.locator("textarea.block-edit").fill("First edit")

            if case == "rejected":
                await open_tree("B")
                await page.wait_for_function("document.querySelector('#save-state').textContent==='Not saved'", timeout=8000)
                assert await title.text_content() == "A"
                assert await buffer.input_value() == "First edit\n"
                assert "Original A" in source.read_text(encoding="utf-8")
                # Navigation retries the still-present edit, not a blank page.
                await open_tree("B")
                await opened("B")
                await open_tree("A")
                await opened("A")
                assert await buffer.input_value() == "First edit\n"
                assert responses == [500, 200], responses
            else:
                await asyncio.wait_for(first_ready.wait(), 8)
                if case == "navigate-during-get":
                    await saved()
                    await open_tree("B")
                    await asyncio.wait_for(get_ready.wait(), 8)
                    await page.locator("#preview").get_by_text("First edit", exact=True).click()
                    await page.locator("textarea.block-edit").fill("Second edit")
                    get_release.set()
                    await opened("B")
                    await open_tree("A")
                    await opened("A")
                    assert await buffer.input_value() == "Second edit\n"
                    assert len(writes) == 2
                    assert "Second edit" in source.read_text(encoding="utf-8")
                    assert not errors, errors
                    print(f"PASS {case}: PUT statuses {responses}", flush=True)
                    return
                if delayed:
                    if case == "rename":
                        await title.fill("Final name")
                    elif case == "title":
                        await title.fill("New title")
                    elif case == "icon":
                        await page.locator("#page-icon").click()
                        choice = page.locator("button[data-emoji]:not([data-emoji=''])").first
                        emoji = await choice.get_attribute("data-emoji")
                        await choice.click()
                    else:
                        await page.locator("textarea.block-edit").fill("Second edit")
                    # Wait until the debounce of the newer edit has expired.
                    await asyncio.sleep(1.05)
                    assert len(writes) == 1, writes
                    assert await badge.text_content() == "Saving…"
                    if case in {"navigate", "navigate-latest"}:
                        await open_tree("B")
                        if case == "navigate-latest":
                            await open_tree("C")
                        await asyncio.sleep(.2)
                        assert await title.text_content() == "A", "navigation discarded the current editor"
                    elif case == "create":
                        await page.locator("#new-page-btn").click()
                        await asyncio.sleep(.2)
                        assert await title.text_content() == "A", "new page opened before save completed"
                    elif case == "workspace":
                        await page.locator("#ws-name").click()
                        await page.get_by_text("Open another folder…", exact=True).click()
                        await asyncio.sleep(.2)
                        assert await title.text_content() == "A", "workspace changed before save completed"
                    release.set()
                if case == "fast":
                    await saved()
                    await page.locator("textarea.block-edit").fill("Second edit")
                if case in {"metadata-conflict", "same-timestamp", "removed"}:
                    await page.wait_for_function("document.querySelector('#save-state').textContent==='Conflict'", timeout=8000)
                    assert await buffer.input_value() == "First edit\n"
                    await open_tree("B")
                    await asyncio.sleep(.2)
                    assert await title.text_content() == "A"
                    assert responses == [409], responses
                    if case == "removed":
                        assert not source.exists()
                        # Explicit Keep my version may overwrite an existing
                        # file, but must not silently resurrect a missing path.
                        await page.locator('#banner [data-act="keep"]').click()
                        await page.wait_for_function("document.querySelector('#save-state').textContent==='Conflict'")
                        assert await buffer.input_value() == "First edit\n"
                        assert not source.exists()
                        assert responses == [409, 409], responses
                    else:
                        disk = source.read_text(encoding="utf-8")
                        if case == "metadata-conflict":
                            assert "icon: external" in disk
                            assert "tags: " in disk and "external" in disk
                        else:
                            assert "custom: external" in disk
                        # An explicit decision to reload still works.
                        await page.locator('#banner [data-act="reload"]').click()
                        await page.wait_for_function("document.querySelector('#editor').value.includes('Original A')")
                        assert await buffer.input_value() == "Original A\n"
                elif case == "workspace":
                    await page.locator('.tree-row[data-path="X.md"]').wait_for(timeout=8000)
                    await open_tree("X")
                    await opened("X")
                    assert "Second edit" in source.read_text(encoding="utf-8")
                    assert len(writes) == 2, writes
                elif case in {"navigate", "navigate-latest", "create"}:
                    if case == "create":
                        await page.wait_for_function("document.querySelector('#page-title').textContent!=='A'")
                    else:
                        await opened("C" if case == "navigate-latest" else "B")
                    await open_tree("A")
                    await opened("A")
                    assert await buffer.input_value() == "Second edit\n"
                    assert "Second edit" in source.read_text(encoding="utf-8")
                    assert len(writes) == 2, writes
                else:
                    await saved()
                    if case in {"title", "rename"}:
                        name = "New title" if case == "title" else "Final name"
                        await opened(name)
                        assert (vault / f"{name}.md").is_file()
                        assert not source.exists()
                        assert len(writes) == 2, writes
                        if case == "rename":
                            assert writes[1]["path"] == "First name.md", writes
                        else:
                            assert "First edit" in (vault / f"{name}.md").read_text(encoding="utf-8")
                        await page.reload()
                        await opened(name)
                    else:
                        expected = "Second edit" if case in {"fast", "queued"} else "First edit"
                        assert await buffer.input_value() == expected + "\n"
                        disk = source.read_text(encoding="utf-8")
                        assert expected in disk, disk
                        if case == "icon":
                            assert emoji in disk
                            assert len(writes) == 2
                        elif case == "quiet-touch":
                            # The bytes did not change, so the strong revision
                            # accepts the first PUT regardless of mtime.
                            assert responses == [200], responses
                            assert writes[0]["expectRevision"], writes
                        else:
                            assert len(writes) == (1 if case == "single" else 2), writes
                        await page.reload()
                        await opened("A")
                        assert await buffer.input_value() == expected + "\n"
            assert not errors, errors
            print(f"PASS {case}: PUT statuses {responses}", flush=True)
        finally:
            release.set()
            get_release.set()
            await context.close()
            process.terminate()
            try:
                process.wait(timeout=5)
            except subprocess.TimeoutExpired:
                process.kill()
                process.wait()


async def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("collector", type=Path)
    parser.add_argument("--chromium", type=Path)
    parser.add_argument("--case", choices=CASES, action="append")
    args = parser.parse_args()
    binary = args.collector.resolve(strict=True)
    async with async_playwright() as playwright:
        options = {}
        if args.chromium:
            options["executable_path"] = str(args.chromium.resolve(strict=True))
        browser = await playwright.chromium.launch(**options)
        try:
            for case in args.case or CASES:
                await check(browser, binary, case)
        finally:
            await browser.close()


if __name__ == "__main__":
    asyncio.run(main())
