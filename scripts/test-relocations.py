#!/usr/bin/env python3
"""Actual browser tests for previewed, revision-safe relative link updates."""
import argparse
import asyncio
import os
from pathlib import Path
import subprocess
import tempfile

from playwright.async_api import async_playwright, expect


async def check(browser,binary):
    with tempfile.TemporaryDirectory(prefix="collector-relocation-") as directory:
        base=Path(directory)
        vault=base/"vault"
        for p in ["A","B/Deep","Folder","assets"]:
            (vault/p).mkdir(parents=True)
        (vault/"Original.md").write_text("Original body\n")
        source=vault/"Source.md"
        original="[[Original#heading|label]] [link](Original.md) ![folder asset](Folder/asset.bin)\n"
        source.write_text(original)
        (vault/"A/Moving.md").write_text("![asset](../assets/a%2520.pdf)\n\n[ref](../Original.md)\n")
        (vault/"B/Deep/Existing.md").write_text("Destination\n")
        (vault/"Folder/Child.md").write_text("Child\n")
        (vault/"Folder/asset.bin").write_bytes(b"asset")
        (vault/"assets/a%20.pdf").write_bytes(b"literal percent")
        env={**os.environ,"HOME":str(base),"USERPROFILE":str(base),"APPDATA":str(base/"config"),
             "XDG_CONFIG_HOME":str(base/"config"),"COLLECTOR_NO_OPEN":"1","COLLECTOR_BROWSER":"1"}
        proc=subprocess.Popen([str(binary),"-browser","-w",str(vault),"-port","0"],
                              env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
        context=await browser.new_context(viewport={"width":1200,"height":900})
        errors=[]
        try:
            line=await asyncio.wait_for(asyncio.to_thread(proc.stdout.readline),8)
            assert line.startswith("collector running at "),line
            url=line.strip().split("collector running at ",1)[1]
            page=await context.new_page()
            page.set_default_timeout(8000)
            page.on("pageerror",lambda err:errors.append(str(err)))
            await page.goto(url+"#Original.md")
            await expect(page.locator("#page-title")).to_have_text("Original")

            async def rename(name,expected_path):
                await page.locator("#page-title").fill(name)
                await page.locator("#page-meta").click()
                await page.wait_for_function("p=>collector.state.page.path===p&&!collector.state.saving&&!collector.state.dirty",arg=expected_path)
                await expect(page.locator("#link-review-btn")).to_be_visible()

            async def preview():
                await page.locator("#link-review-btn").click()
                dlg=page.get_by_role("dialog",name="Review link updates")
                await expect(dlg).to_be_visible()
                return dlg

            async def apply(dlg,expected):
                await dlg.get_by_role("button",name="Update links",exact=True).click()
                await expect(dlg.get_by_role("status")).to_contain_text(expected)
                await dlg.get_by_role("button",name="Close",exact=True).last.click()
                await expect(dlg).to_have_count(0)

            # Title autosave can rename, but it must never automatically
            # rewrite another page. Review literal before/after targets.
            await rename("Renamed","Renamed.md")
            assert source.read_text()==original
            dlg=await preview()
            await expect(dlg).to_contain_text("Original →")
            await expect(dlg).to_contain_text("./Renamed.md")
            await apply(dlg,"Updated 2 of 2 notes")
            expected=original.replace("[[Original#","[[./Renamed.md#").replace("(Original.md)","(Renamed.md)")
            assert source.read_text()==expected,source.read_text()
            assert "[ref](../Renamed.md)" in (vault/"A/Moving.md").read_text()
            print("PASS title rename offers explicit preview before rewriting other notes and preserves aliases/fragments",flush=True)

            # Actual tree drag of the current page into a deeper directory;
            # its relative attachment and note paths only change on approval.
            await page.locator('.tree-row[data-path="A"]').click()
            await page.locator('.tree-row[data-path="B"]').click()
            await page.locator('.tree-row[data-path="A/Moving.md"]').click()
            await expect(page.locator("#page-title")).to_have_text("Moving")
            prior=(vault/"A/Moving.md").read_text()
            await page.locator('.tree-row[data-path="A/Moving.md"]').drag_to(page.locator('.tree-row[data-path="B/Deep"]'))
            await page.wait_for_function("collector.state.page.path==='B/Deep/Moving.md'")
            assert not (vault/"A/Moving.md").exists()
            assert (vault/"B/Deep/Moving.md").read_text()==prior
            dlg=await preview()
            await expect(dlg).to_contain_text("../../assets/a%2520.pdf")
            await apply(dlg,"Updated 1 of 1 notes")
            assert (vault/"B/Deep/Moving.md").read_text()==prior.replace("../","../../")
            assert (vault/"assets/a%20.pdf").read_bytes()==b"literal percent"
            await page.wait_for_function("collector.state.page.body.includes('../../assets/a%2520.pdf')")
            print("PASS page drag preserves current editor and rebases percent-encoded attachment only after approval",flush=True)

            # Rename again and inject a same-mtime independent edit after
            # preview exists. The apply request must not overwrite that edit.
            await page.locator('.tree-row[data-path="Renamed.md"]').click()
            await expect(page.locator("#page-title")).to_have_text("Renamed")
            await rename("Changed","Changed.md")
            dlg=await preview()
            old_stamp=source.stat()
            external=expected+"Independent edit.\n"
            source.write_text(external)
            os.utime(source,ns=(old_stamp.st_atime_ns,old_stamp.st_mtime_ns))
            await dlg.get_by_role("button",name="Update links",exact=True).click()
            await expect(dlg.get_by_role("status")).to_contain_text("Updated 0 of 2 notes")
            await expect(dlg).to_contain_text("conflict")
            assert source.read_text()==external
            assert "(../../Renamed.md)" in (vault/"B/Deep/Moving.md").read_text()
            await dlg.get_by_role("button",name="Close",exact=True).last.click()
            print("PASS conflicting independent edit prevents all previewed writes",flush=True)

            # A folder drag physically moves its children, but leaving links
            # unchanged is an explicit option; no attachment content changes.
            await page.locator('.tree-row[data-path="Folder"]').click()
            await page.locator('.tree-row[data-path="Folder/Child.md"]').click()
            await expect(page.locator("#page-title")).to_have_text("Child")
            await page.locator('.tree-row[data-path="Folder"]').drag_to(page.locator('.tree-row[data-path="B"]'))
            await page.wait_for_function("collector.state.page.path==='B/Folder/Child.md'")
            dlg=await preview()
            await expect(dlg).to_contain_text("B/Folder/asset.bin")
            await dlg.get_by_role("button",name="Keep links unchanged").click()
            await expect(dlg).to_have_count(0)
            assert source.read_text()==external
            assert (vault/"B/Folder/asset.bin").read_bytes()==b"asset"
            assert not (vault/"Folder").exists()
            assert not errors,errors
            print("PASS folder drag keeps active descendant, discard leaves other pages unchanged and asset bytes intact",flush=True)
        finally:
            await context.close()
            proc.terminate()
            try:proc.wait(timeout=5)
            except subprocess.TimeoutExpired:proc.kill();proc.wait()


async def main():
    parser=argparse.ArgumentParser()
    parser.add_argument("binary",type=Path)
    parser.add_argument("--chromium",type=Path)
    args=parser.parse_args()
    async with async_playwright() as playwright:
        options={"headless":True}
        if args.chromium:options["executable_path"]=str(args.chromium.resolve(strict=True))
        browser=await playwright.chromium.launch(**options)
        try:await check(browser,args.binary.resolve(strict=True))
        finally:await browser.close()


if __name__=="__main__":
    asyncio.run(main())
