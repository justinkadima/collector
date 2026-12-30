#!/usr/bin/env python3
"""Actual browser tests for safe local link resolution and diagnostics."""
import argparse
import asyncio
import os
from pathlib import Path
import struct
import subprocess
import tempfile
import zlib

from playwright.async_api import async_playwright, expect


def png():
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind+data))
    return (b"\x89PNG\r\n\x1a\n" +
            chunk(b"IHDR", struct.pack(">IIBBBBB", 1,1,8,2,0,0,0)) +
            chunk(b"IDAT", zlib.compress(b"\x00\x80\x80\x80")) + chunk(b"IEND", b""))


async def check(browser, binary):
    with tempfile.TemporaryDirectory(prefix="collector-link-test-") as directory:
        base = Path(directory)
        vault = base / "vault"
        for p in ["A", "Notes", "assets"]:
            (vault / p).mkdir(parents=True)
        (vault / "Dup.md").write_text("Root duplicate\n")
        (vault / "A" / "Dup.md").write_text("Nested duplicate\n")
        (vault / "A" / "Café Notes.md").write_text("Unicode page\n")
        (vault / "A" / "A&B.md").write_text("Ampersand page\n")
        (vault / "assets" / "Café image.png").write_bytes(png())
        (vault / "assets" / "a%20b.png").write_bytes(png())
        original = (
            "[[Dup]] [[A/Dup|Qualified]] [[Missing]] [[Wrong/Dup]]\n\n"
            "[encoded](../A/Caf%C3%A9%20Notes.md#heading) "
            "[escaped](../A/Café\\ Notes.md) [angle](<../A/Café Notes.md>) "
            "[amp](../A/A&B.md) [absent](../A/Absent.md)\n\n"
            "![image](../assets/Caf%C3%A9%20image.png)\n\n"
            "![literal](../assets/a%2520b.png)\n\n"
            "![absent](../assets/Absent.png)\n\n"
            "[escape](../../outside.md) [remote](https://example.com/none.md) `[[example]]`\n\n"
            "Write here\n"
        )
        source = vault / "Notes" / "Home.md"
        source.write_text(original)
        env = {**os.environ, "HOME": str(base), "USERPROFILE": str(base),
               "APPDATA": str(base / "config"), "XDG_CONFIG_HOME": str(base / "config"),
               "COLLECTOR_NO_OPEN": "1", "COLLECTOR_BROWSER": "1"}
        proc = subprocess.Popen([str(binary), "-browser", "-w", str(vault), "-port", "0"],
                                env=env, stdout=subprocess.PIPE, stderr=subprocess.PIPE, text=True)
        context = await browser.new_context(viewport={"width": 1200, "height": 900})
        errors = []
        try:
            line = await asyncio.wait_for(asyncio.to_thread(proc.stdout.readline),8)
            assert line.startswith("collector running at "),line
            url = line.strip().split("collector running at ",1)[1]
            page = await context.new_page()
            page.set_default_timeout(8000)
            page.on("pageerror",lambda err: errors.append(str(err)))

            async def home():
                await page.goto(url+"#Notes/Home.md")
                await page.reload()
                await expect(page.locator("#page-title")).to_have_text("Home")
                await expect(page.locator('#preview [data-wiki="Dup"]')).to_have_class("wikilink ambiguous")

            await home()
            await expect(page.locator('#preview [data-wiki="Wrong/Dup"]')).to_have_class("wikilink missing")
            await expect(page.locator('#preview [data-wiki="Missing"]')).to_have_class("wikilink missing")
            await expect(page.locator('#preview [data-wiki="A/Dup"]')).to_have_class("wikilink")
            await expect(page.locator("#preview .internal-link.missing").get_by_text("absent", exact=True)).to_have_count(1)
            await page.wait_for_function("Array.from(document.querySelectorAll('#preview img')).filter(i=>i.alt==='image'||i.alt==='literal').every(i=>i.complete&&i.naturalWidth===1) && document.querySelectorAll('#preview img').length>=2")
            await page.locator('#preview [data-wiki="Dup"]').click()
            choices = page.get_by_role("dialog",name="Choose a page")
            await expect(choices).to_be_visible()
            await expect(choices.get_by_role("button",name="Open A/Dup.md")).to_be_visible()
            await expect(choices.get_by_role("button",name="Open Dup.md")).to_be_visible()
            assert await page.evaluate("collector.state.page.path")=="Notes/Home.md"
            await choices.get_by_role("button",name="Open A/Dup.md").click()
            await expect(page.locator("#preview").get_by_text("Nested duplicate")).to_be_visible()
            print("PASS ambiguous wiki shows exact candidates and does not silently navigate",flush=True)

            for label,expected in [("Qualified","Nested duplicate"),("encoded","Unicode page"),
                                   ("escaped","Unicode page"),("angle","Unicode page"),("amp","Ampersand page")]:
                await home()
                await page.locator("#preview").get_by_text(label,exact=True).click()
                await expect(page.locator("#preview").get_by_text(expected,exact=True)).to_be_visible()
            print("PASS qualified wiki and encoded/escaped/angle/ampersand Markdown navigation",flush=True)

            await home()
            await page.locator("#ws-btn").click()
            await page.get_by_role("button",name="Link diagnostics…",exact=True).click()
            diag=page.get_by_role("dialog",name="Link diagnostics")
            await expect(diag.get_by_role("status")).to_contain_text("6 local references")
            await expect(diag.locator(".diagnostic-row")).to_have_count(6)
            texts=await diag.locator(".diagnostic-row").all_text_contents()
            assert all(any(x in row for row in texts) for x in ["Dup","Wrong/Dup","Missing","../A/Absent.md","../assets/Absent.png","../../outside.md"]),texts
            assert not any("example.com" in row or "[[example]]" in row for row in texts)
            await diag.locator(".diagnostic-row").filter(has_text="../A/Absent.md").get_by_role("button",name="Open source Notes/Home.md line 3").click()
            await expect(diag).to_have_count(0)
            assert source.read_text()==original
            print("PASS diagnostics distinguish missing/ambiguous/invalid targets, exclude remote/code, source navigation is read-only",flush=True)

            await page.locator("#preview").get_by_text("Write here",exact=True).click()
            await page.locator(".block-edit").press("End")
            await page.keyboard.type(" [[Dup", delay=30)
            picker=page.locator(".link-menu")
            await expect(picker).to_be_visible()
            await picker.locator(".link-row").filter(has=page.locator(".link-dir",has_text="A")).click()
            await page.wait_for_function("collector.state.page.body.includes('[[A/Dup.md|Dup]]')")
            await page.wait_for_function("!collector.state.dirty&&!collector.state.saving")
            assert "[[A/Dup.md|Dup]]" in source.read_text()
            assert not errors,errors
            print("PASS picker inserts explicitly qualified link for duplicate title; encoded images loaded",flush=True)
        finally:
            await context.close()
            proc.terminate()
            try: proc.wait(timeout=5)
            except subprocess.TimeoutExpired:
                proc.kill();proc.wait()


async def main():
    parser=argparse.ArgumentParser()
    parser.add_argument("binary",type=Path)
    parser.add_argument("--chromium",type=Path)
    args=parser.parse_args()
    async with async_playwright() as playwright:
        options={"headless":True}
        if args.chromium: options["executable_path"]=str(args.chromium.resolve(strict=True))
        browser=await playwright.chromium.launch(**options)
        try: await check(browser,args.binary.resolve(strict=True))
        finally: await browser.close()


if __name__=="__main__":
    asyncio.run(main())
