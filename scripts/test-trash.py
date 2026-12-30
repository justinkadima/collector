#!/usr/bin/env python3
"""Exercise the real Trash UI, API and filesystem in a disposable vault."""
import argparse
import asyncio
import os
from pathlib import Path
import subprocess
import tempfile
from urllib.parse import parse_qs, urlsplit

from playwright.async_api import async_playwright, expect


async def check(browser, binary):
    with tempfile.TemporaryDirectory(prefix="collector-trash-") as directory:
        base = Path(directory)
        vault = base / "vault"
        (vault / "Folder").mkdir(parents=True)
        (vault / "Folder" / "Note.md").write_text("uniquequartz [[Home]]\n")
        (vault / "Folder" / "asset.bin").write_bytes(b"\x00\xff\x01")
        (vault / "Single.md").write_text("singleoriginal\n")
        (vault / "Home.md").write_text("[[Note]] and [[Single]]\n")
        legacy = vault / ".collector" / "trash" / "20261101-123456"
        legacy.mkdir(parents=True)
        (legacy / "Legacy.md").write_text("legacyoriginal\n")
        env = {**os.environ, "HOME": str(base), "USERPROFILE": str(base),
               "APPDATA": str(base / "config"), "XDG_CONFIG_HOME": str(base / "config"),
               "COLLECTOR_NO_OPEN": "1", "COLLECTOR_BROWSER": "1"}
        proc = subprocess.Popen([str(binary), "-browser", "-w", str(vault), "-port", "0"],
                                env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        context = await browser.new_context(viewport={"width": 1024, "height": 768})
        errors = []
        try:
            line = await asyncio.wait_for(asyncio.to_thread(proc.stdout.readline), 8)
            assert line.startswith("collector running at "), line
            url = line.strip().split("collector running at ", 1)[1]
            token = parse_qs(urlsplit(url).query)["t"][0]
            headers = {"X-Collector-Token": token}
            page = await context.new_page()
            page.on("pageerror", lambda err: errors.append(str(err)))
            await page.goto(url + "#Home.md")
            await expect(page.locator("#preview .wikilink")).to_have_count(2)
            for path, label in [("Single.md", "Move to trash"), ("Folder", "Delete folder")]:
                row = page.locator(f'.tree-row[data-path="{path}"]')
                await row.hover()
                await row.locator(".row-more").click()
                await page.get_by_role("button", name=label, exact=True).click()
                await page.locator('.scrim [data-act="ok"]').click()
                await expect(row).to_have_count(0)
            assert not (vault / "Single.md").exists()
            assert not (vault / "Folder").exists()
            # Make a collision outside Collector and reload the tree.
            # R08 tracks the watcher suppression when a just-deleted folder
            # is recreated externally before the own-write window expires.
            (vault / "Folder").mkdir()
            (vault / "Folder" / "Live.md").write_text("live bytes\n")
            await page.reload()
            await expect(page.locator('.tree-row[data-path="Folder"]')).to_have_count(1)
            await expect(page.locator('#preview .wikilink.missing')).to_have_count(2)
            await page.locator("#ws-btn").click()
            await page.get_by_role("button", name="Trash…", exact=True).click()
            dialog = page.get_by_role("dialog", name="Trash")
            await expect(dialog).to_be_visible()
            await expect(dialog.locator(".trash-row")).to_have_count(3)
            await expect(dialog.get_by_text("older trash", exact=False)).to_have_count(1)
            await dialog.get_by_role("button", name="Restore Folder", exact=True).click()
            await expect(dialog.get_by_role("status")).to_contain_text("occupied")
            assert (vault / "Folder" / "Live.md").read_text() == "live bytes\n"
            row = dialog.locator(".trash-row").filter(has_text="Folder")
            await row.get_by_role("textbox", name="Restore to another path").fill("Recovered")
            await row.get_by_role("button", name="Restore to new path: Folder", exact=True).click()
            await expect(dialog.get_by_role("status")).to_contain_text("Restored Recovered")
            await expect(dialog.locator(".trash-row")).to_have_count(2)
            assert (vault / "Recovered" / "Note.md").read_text() == "uniquequartz [[Home]]\n"
            assert (vault / "Recovered" / "asset.bin").read_bytes() == b"\x00\xff\x01"
            for name in ["Single.md", "Legacy.md"]:
                await dialog.get_by_role("button", name=f"Restore {name}", exact=True).click()
                await expect(dialog.get_by_role("status")).to_contain_text(f"Restored {name}")
            await expect(dialog.get_by_text("Trash is empty.")).to_be_visible()
            await page.keyboard.press("Escape")
            await expect(dialog).to_have_count(0)
            assert (vault / "Single.md").read_text() == "singleoriginal\n"
            assert (vault / "Legacy.md").read_text() == "legacyoriginal\n"
            assert (vault / "Folder" / "Live.md").read_text() == "live bytes\n"
            await expect(page.locator('.tree-row[data-path="Recovered"]')).to_have_count(1)
            await expect(page.locator('#preview .wikilink.missing')).to_have_count(0)
            await expect(page.locator('#backlinks .backlink[data-path="Recovered/Note.md"]')).to_be_visible()
            root = urlsplit(url)
            api_base = f"{root.scheme}://{root.netloc}"
            search = await context.request.get(api_base + "/api/search?q=uniquequartz", headers=headers)
            assert search.ok and [p["path"] for p in (await search.json())["results"]] == ["Recovered/Note.md"]
            assert not errors, errors
            print("PASS trash: UI delete, folder collision and alternate restore, bytes, legacy restore, page restore, links/backlinks/search, Escape", flush=True)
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
