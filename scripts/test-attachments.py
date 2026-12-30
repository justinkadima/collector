#!/usr/bin/env python3
"""Real browser + server attachment parity, using only a disposable vault."""
import argparse
import asyncio
import base64
import io
import json
import os
from pathlib import Path
import struct
import subprocess
import tempfile
import wave
import zlib
from urllib.parse import quote
from playwright.async_api import async_playwright, expect

def png():
    def chunk(kind, data):
        return struct.pack(">I", len(data)) + kind + data + struct.pack(">I", zlib.crc32(kind+data))
    return b"\x89PNG\r\n\x1a\n"+chunk(b"IHDR",struct.pack(">IIBBBBB",1,1,8,2,0,0,0))+chunk(b"IDAT",zlib.compress(b"\x00\x80\x40\x20"))+chunk(b"IEND",b"")

def wav():
    out=io.BytesIO()
    with wave.open(out,"wb") as f:
        f.setparams((1,2,8000,0,"NONE","not compressed"))
        f.writeframes(b"\x00\x00"*800)
    return out.getvalue()

async def check(browser,binary,chromium):
    with tempfile.TemporaryDirectory(prefix="collector-attachment-test-") as temp:
        base=Path(temp)
        vault=base/"vault"
        (vault/"Notes"/"Deep").mkdir(parents=True)
        (vault/"assets"/"Nested").mkdir(parents=True)
        assets={
            "assets/Nested/Café & (x)#.png":png(),
            "assets/Nested/a%20b.png":png(),
            "assets/Nested/Audio 100%.wav":wav(),
            "assets/Nested/file %20 &.txt":b"EXACT original file bytes",
        }
        for name,data in assets.items():
            (vault/name).write_bytes(data)
        targets={name:"../../"+quote(name,safe="/") for name in assets}
        body="\n\n".join("![%s](%s)"%(label,targets[name]) for label,name in zip(["image","literal","audio","file"],assets))
        body+="\n\n![missing](../../assets/missing.pdf)\n\n[external](https://example.invalid/test)\n"
        source=vault/"Notes"/"Deep"/"Parity.md"
        source.write_text(body)
        # Separate print fixture has local image and text only.
        printbody="Real print fixture\n\n![image]("+targets[next(iter(assets))]+")\n"
        (vault/"Notes"/"Deep"/"Print.md").write_text(printbody)
        (vault/"Other.md").write_text("Unrelated note\n")
        # Native-open adapter records exact argv only; no actual OS viewer.
        log=base/"native-open.log"
        fake=base/"bin"
        fake.mkdir()
        launcher=fake/"xdg-open"
        launcher.write_text('#!/bin/sh\nprintf "%s\\n" "$@" >> "$COLLECTOR_TEST_OPEN_LOG"\n')
        launcher.chmod(0o755)
        env={**os.environ,"HOME":str(base),"USERPROFILE":str(base),"APPDATA":str(base/"config"),
             "XDG_CONFIG_HOME":str(base/"config"),"COLLECTOR_NO_OPEN":"1","COLLECTOR_BROWSER":"1",
             "COLLECTOR_TEST_OPEN_LOG":str(log),"PATH":str(fake)+os.pathsep+str(chromium.parent)+os.pathsep+os.environ["PATH"]}
        proc=subprocess.Popen([str(binary),"-browser","-w",str(vault),"-port","0"],env=env,
                              stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
        context=await browser.new_context(viewport={"width":1200,"height":900})
        errors=[]
        try:
            line=await asyncio.wait_for(asyncio.to_thread(proc.stdout.readline),8)
            assert line.startswith("collector running at "),line
            url=line.strip().split("collector running at ",1)[1]
            page=await context.new_page()
            page.set_default_timeout(10000)
            page.on("pageerror",lambda err:errors.append(str(err)))
            await page.route("https://example.invalid/**",lambda route:route.abort())
            await page.goto(url+"#Notes/Deep/Parity.md")
            await expect(page.locator("#page-title")).to_have_text("Parity")
            await page.wait_for_function("Array.from(document.querySelectorAll('#preview img')).length===2 && Array.from(document.querySelectorAll('#preview img')).every(i=>i.complete&&i.naturalWidth===1)")
            await page.wait_for_function("document.querySelector('#preview audio')?.readyState>=1")
            assert await page.locator("#preview audio").evaluate("(a)=>a.duration")>0
            for label,name in zip(["image","literal","audio","file"],assets):
                loc=page.locator(f'#preview img[alt="{label}"]') if label in ["image","literal"] else (page.locator("#preview audio") if label=="audio" else page.locator("#preview .md-file").filter(has_text="file").first)
                ref=await loc.get_attribute("src" if label!="file" else "href")
                got=await context.request.get(url.split("?")[0].rstrip("/")+ref)
                assert got.ok and await got.body()==assets[name],(label,got.status,ref)
            print("PASS actual nested Unicode/percent/ampersand/parenthesis images, audio metadata and exact served bytes",flush=True)

            card=page.locator("#preview .md-file").filter(has_text="file").first
            async with page.expect_response(lambda r:"/api/open-file" in r.url) as open_response:
                await card.click()
            assert (await open_response.value).ok
            for _ in range(50):
                if log.exists(): break
                await asyncio.sleep(.02)
            assert log.read_text().splitlines()==[str(vault/"assets/Nested/file %20 &.txt")]
            async with page.expect_response(lambda r:"/api/open-file" in r.url) as missing_response:
                await page.locator("#preview .md-file").filter(has_text="missing").click()
            assert not (await missing_response.value).ok
            assert len(log.read_text().splitlines())==1
            print("PASS native-open HTTP resolves exactly the displayed file; missing file never reaches OS adapter",flush=True)

            async def export(fmt,destination,menu=None):
                async def export_route(route):
                    payload=route.request.post_data_json
                    payload["dst"]=str(destination)
                    response=await route.fetch(post_data=json.dumps(payload),headers={**route.request.headers,"Content-Type":"application/json"})
                    await route.fulfill(response=response)
                await page.route("**/api/export",export_route)
                try:
                    await (menu if menu is not None else page.locator("#page-menu")).click()
                    async with page.expect_response(lambda r:"/api/export" in r.url,timeout=70000) as result:
                        await page.get_by_role("button",name="Export as "+fmt+"…",exact=True).click()
                    res=await result.value
                    assert res.ok,(res.status,await res.text())
                finally:
                    await page.unroute("**/api/export",export_route)
            out=base/"parity.html"
            await export("HTML",out)
            exported=out.read_text()
            for name,data in assets.items():
                assert base64.b64encode(data).decode() in exported,name
            assert "https://example.invalid/test" in exported
            assert "collector-asset:" not in exported
            assert source.read_text()==body
            print("PASS actual HTML export contains exact asset bytes, remote link stays remote and source remains unchanged",flush=True)
            # Exporting a different tree row is not an export of the editor.
            other_row=page.locator('.tree-row[data-path="Other.md"] .row-more')
            await page.locator('.tree-row[data-path="Other.md"]').hover()
            other_out=base/"other.html"
            await export("HTML",other_out,other_row)
            assert "Unrelated note" in other_out.read_text()
            assert "EXACT original file bytes" not in other_out.read_text()
            await expect(page.locator("#page-title")).to_have_text("Parity")
            print("PASS export from another tree row selects that row without changing editor",flush=True)

            await page.evaluate("collector.openPage('Notes/Deep/Print.md')")
            await expect(page.locator("#page-title")).to_have_text("Print")
            pdf=base/"parity.pdf"
            pdf.write_bytes(b"old output must not be mistaken for a PDF")
            await export("PDF",pdf)
            assert pdf.read_bytes().startswith(b"%PDF-")
            listing=subprocess.check_output(["pdfimages","-list",str(pdf)],text=True)
            assert any(line.strip().startswith("1 ") for line in listing.splitlines()[2:]),listing
            assert "Real print fixture" in subprocess.check_output(["pdftotext",str(pdf),"-"],text=True)
            print(f"PASS actual PDF export {pdf.stat().st_size} bytes, embedded image and fixture text verified",flush=True)

            # Delay a real drag-and-drop upload response until navigation.
            await page.evaluate("collector.openPage('Notes/Deep/Parity.md')")
            await expect(page.locator("#page-title")).to_have_text("Parity")
            received=asyncio.Event()
            release=asyncio.Event()
            async def delayed_upload(route):
                response=await route.fetch()
                assert response.ok
                received.set()
                await release.wait()
                await route.fulfill(response=response)
            await page.route("**/api/upload?*",delayed_upload)
            await page.evaluate("""() => {
              const dt=new DataTransfer();dt.items.add(new File(['dropped content'],'Dropped File.txt'));
              document.querySelector('#preview').dispatchEvent(new DragEvent('drop',{bubbles:true,cancelable:true,dataTransfer:dt}));
            }""")
            await asyncio.wait_for(received.wait(),8)
            await page.evaluate("collector.openPage('Other.md')")
            await expect(page.locator("#page-title")).to_have_text("Other")
            release.set()
            await expect(page.get_by_text("Attachment saved to the original workspace; not inserted into another page")).to_be_visible()
            assert (vault/"attachments"/"Dropped-File.txt").read_bytes()==b"dropped content"
            assert (vault/"Other.md").read_text()=="Unrelated note\n"
            assert source.read_text()==body
            assert not errors,errors
            print("PASS delayed drop response cannot insert into another note; original attachment preserved",flush=True)
        finally:
            await context.close()
            proc.terminate()
            try: proc.wait(timeout=5)
            except subprocess.TimeoutExpired: proc.kill();proc.wait()

async def main():
    a=argparse.ArgumentParser()
    a.add_argument("binary",type=Path)
    a.add_argument("--chromium",required=True,type=Path)
    args=a.parse_args()
    async with async_playwright() as p:
        browser=await p.chromium.launch(executable_path=str(args.chromium.resolve()),headless=True)
        try: await check(browser,args.binary.resolve(),args.chromium.resolve())
        finally: await browser.close()
if __name__=="__main__": asyncio.run(main())
