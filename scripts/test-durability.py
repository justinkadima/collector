#!/usr/bin/env python3
"""Real browser/server/MCP durability regressions, isolated synthetic vaults."""
import argparse
import asyncio
import json
import os
from pathlib import Path
import subprocess
import tempfile
from playwright.async_api import async_playwright, expect

async def mcp_append(binary,vault,env,path,markdown):
    p=await asyncio.create_subprocess_exec(str(binary),"mcp","-w",str(vault),env=env,
            stdin=asyncio.subprocess.PIPE,stdout=asyncio.subprocess.PIPE,stderr=asyncio.subprocess.PIPE)
    async def send(message):
        p.stdin.write((json.dumps({"jsonrpc":"2.0",**message})+"\n").encode())
        await p.stdin.drain()
    async def response(id):
        while True:
            line=await asyncio.wait_for(p.stdout.readline(),8)
            assert line,await p.stderr.read()
            obj=json.loads(line)
            if obj.get("id")==id:
                assert "error" not in obj,obj
                return obj["result"]
    try:
        await send({"id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"durability-test","version":"1"}}})
        await response(1)
        await send({"method":"notifications/initialized"})
        await send({"id":2,"method":"tools/call","params":{"name":"append_to_page","arguments":{"path":path,"markdown":markdown}}})
        result=await response(2)
        assert not result.get("isError"),result
    finally:
        p.stdin.close()
        try: await asyncio.wait_for(p.wait(),5)
        except asyncio.TimeoutError: p.kill();await p.wait()

async def check(browser,binary):
    with tempfile.TemporaryDirectory(prefix="collector-durability-") as temp:
        base=Path(temp);vault=base/"vault";vault.mkdir()
        other=base/"other";other.mkdir()
        (vault/"A.md").write_text("Initial note\n")
        (vault/"B.md").write_text("[[Incoming]]\n")
        (vault/"Work").mkdir()
        (vault/"Work/Old.md").write_text("oldfoldertoken\n")
        (vault/"Workshop").mkdir()
        (vault/"Workshop/Keep.md").write_text("prefixsiblingtoken\n")
        env={**os.environ,"HOME":str(base),"USERPROFILE":str(base),"APPDATA":str(base/"config"),
             "XDG_CONFIG_HOME":str(base/"config"),"COLLECTOR_NO_OPEN":"1","COLLECTOR_BROWSER":"1"}
        proc=subprocess.Popen([str(binary),"-browser","-w",str(vault),"-port","0"],env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
        context=await browser.new_context()
        errors=[]
        try:
            line=await asyncio.wait_for(asyncio.to_thread(proc.stdout.readline),8)
            assert line.startswith("collector running at "),line
            url=line.strip().split("collector running at ",1)[1]
            async def newpage(path):
                p=await context.new_page()
                p.set_default_timeout(8000)
                p.on("pageerror",lambda err:errors.append(str(err)))
                await p.goto(url+"#"+path)
                await p.wait_for_function("(p)=>collector.state.page?.path===p",arg=path)
                return p
            a=await newpage("A.md")
            b=await newpage("A.md")
            async def api(p,path,method="GET",body=None):
                return await p.evaluate("""async ({path,method,body}) => (await import('/api.js')).api(path,method==='GET'?{method}:{method,body})""",{"path":path,"method":method,"body":body})
            async def edit(p,text):
                if not await p.locator(".block-edit").count():
                    await p.locator("#preview p").first.click()
                await p.locator(".block-edit").fill(text)
            async def saved(p):
                await p.wait_for_function("!collector.state.dirty&&!collector.state.saving&&!collector.state.conflict")
                await expect(p.locator("#save-state")).to_have_text("Saved")
            async def wait_search(p,q,count):
                for _ in range(80):
                    if len((await api(p,"/api/search?q="+q))["results"])==count:return
                    await asyncio.sleep(.05)
                raise AssertionError(f"search {q} never reached {count}")
            # Own local write must reach another clean tab, without a reload.
            await edit(a,"First window committed")
            await a.keyboard.press("Control+s")
            await saved(a)
            await b.wait_for_function("collector.state.page.body.includes('First window committed')")
            assert not await b.evaluate("collector.state.conflict")
            print("PASS same-server clean second window receives new revision without stale Saved",flush=True)
            # External MCP updates the shared SQLite cache before the watch tick.
            await a.locator("#page-meta").click()
            await mcp_append(binary,vault,env,"A.md","MCP external commit")
            await a.wait_for_function("collector.state.page.body.includes('MCP external commit')")
            await b.wait_for_function("collector.state.page.body.includes('MCP external commit')")
            print("PASS real stdio MCP update reaches both browser windows despite shared index",flush=True)

            # An acknowledgement in flight must not clear a newer real MCP
            # edit. Commit first, hold HTTP response, then change the disk.
            acked=asyncio.Event();ack_release=asyncio.Event()
            async def held_ack(route):
                if route.request.method!="PUT": await route.continue_();return
                response=await route.fetch()
                assert response.ok
                acked.set();await ack_release.wait()
                await route.fulfill(response=response)
            await a.route("**/api/page",held_ack)
            await edit(a,"Committed before delayed acknowledgement")
            await a.keyboard.press("Control+s")
            await asyncio.wait_for(acked.wait(),8)
            await mcp_append(binary,vault,env,"A.md","Newer MCP revision")
            await a.wait_for_function("collector.state.externalPending")
            ack_release.set()
            await expect(a.locator("#save-state")).to_have_text("Conflict")
            assert "Newer MCP revision" in (vault/"A.md").read_text()
            assert "Committed before delayed acknowledgement" in await a.evaluate("collector.state.page.body")
            await a.unroute("**/api/page",held_ack)
            await a.locator('#banner [data-act="reload"]').click()
            await a.wait_for_function("!collector.state.conflict&&collector.state.page.body.includes('Newer MCP revision')")
            print("PASS real MCP write after commit but before HTTP acknowledgement cannot yield false Saved",flush=True)

            # Pause a dirty write, move an unrelated populated subtree in, and
            # ensure current body/selection survives tree/index maintenance.
            ready=asyncio.Event();release=asyncio.Event()
            async def delayed(route):
                if route.request.method=="PUT":
                    ready.set();await release.wait()
                await route.continue_()
            await a.route("**/api/page",delayed)
            await edit(a,"Unrelated dirty draft")
            await a.keyboard.press("Control+s")
            await asyncio.wait_for(ready.wait(),8)
            incoming=base/"incoming";(incoming/"Deep").mkdir(parents=True)
            (incoming/"Deep/Incoming.md").write_text("incomingtoken\n\n```events\n2027-01-02 10:00 Imported event\n```\n")
            incoming.rename(vault/"Incoming")
            await expect(a.locator('.tree-row[data-path="Incoming"]')).to_be_visible()
            await wait_search(a,"incomingtoken",1)
            result=await api(a,"/api/page?path=Incoming%2FDeep%2FIncoming.md")
            assert [x["path"] for x in result["backlinks"]]==["B.md"],result
            agenda=await api(a,"/api/agenda?from=2027-01-02&to=2027-01-02")
            assert any(x["path"]=="Incoming/Deep/Incoming.md" for x in agenda["events"]),agenda
            assert await a.evaluate("collector.state.page.body.includes('Unrelated dirty draft')&&!collector.state.conflict")
            (vault/"Incoming").rename(incoming)
            await expect(a.locator('.tree-row[data-path="Incoming"]')).to_have_count(0)
            await wait_search(a,"incomingtoken",0)
            agenda=await api(a,"/api/agenda?from=2027-01-02&to=2027-01-02")
            assert not agenda["events"],agenda
            await wait_search(a,"prefixsiblingtoken",1)
            release.set();await saved(a);await a.unroute("**/api/page",delayed)
            print("PASS actual directory move-in/out updates tree, search, backlinks and agenda; unrelated draft preserved",flush=True)

            # Own deletion followed immediately by a populated external
            # recreation must not consume the only relevant directory event.
            await api(a,"/api/delete","POST",{"path":"Work"})
            (vault/"Work").mkdir()
            (vault/"Work/Recreated.md").write_text("recreatedtoken\n")
            await wait_search(a,"recreatedtoken",1)
            await wait_search(a,"oldfoldertoken",0)
            await expect(a.locator('.tree-row[data-path="Work"]')).to_be_visible()
            print("PASS immediate recreation of a just-deleted folder is indexed without restart",flush=True)

            # Two tabs contend for the same page. The stale PUT must return
            # conflict, keep the draft and leave the winner's exact bytes.
            await b.wait_for_function("collector.state.page.body.includes('Unrelated dirty draft')")
            ready.clear();release.clear()
            await b.route("**/api/page",delayed)
            await edit(b,"Losing window draft")
            await b.keyboard.press("Control+s")
            await asyncio.wait_for(ready.wait(),8)
            await edit(a,"Winning window commit")
            await a.keyboard.press("Control+s")
            await saved(a)
            release.set()
            await expect(b.locator("#save-state")).to_have_text("Conflict")
            assert "Losing window draft" in await b.evaluate("collector.state.page.body")
            assert "Winning window commit" in (vault/"A.md").read_text()
            await b.unroute("**/api/page",delayed)
            await b.locator('#banner [data-act="reload"]').click()
            await b.wait_for_function("!collector.state.conflict&&collector.state.page.body.includes('Winning window commit')")
            print("PASS competing windows reject stale revision without overwriting either editor or disk winner",flush=True)

            # Identical bytes in another workspace are not authorization to
            # save there. Pause actual PUT until other window switches.
            identical=(vault/"A.md").read_bytes()
            (other/"A.md").write_bytes(identical)
            ready.clear();release.clear()
            await a.route("**/api/page",delayed)
            await edit(a,"Original workspace draft")
            await a.keyboard.press("Control+s")
            await asyncio.wait_for(ready.wait(),8)
            await api(b,"/api/workspace","POST",{"path":str(other)})
            release.set()
            await expect(a.locator("#save-state")).to_have_text("Workspace changed")
            await a.wait_for_function("!collector.state.saving")
            assert (other/"A.md").read_bytes()==identical
            assert (vault/"A.md").read_bytes()==identical
            assert "Original workspace draft" in await a.evaluate("collector.state.page.body")
            await a.unroute("**/api/page",delayed)
            await a.locator('#banner [data-act="reopen"]').click()
            await saved(a)
            assert "Original workspace draft" in (vault/"A.md").read_text()
            assert (other/"A.md").read_bytes()==identical
            print("PASS stale workspace rejects even identical revision; reopen safely saves only original vault",flush=True)

            # Failure and canceled real browser close retain the unsaved
            # draft. A canceled beforeunload must not send another hidden PUT.
            writes=[]
            async def reject(route):
                if route.request.method=="PUT":
                    writes.append(route.request.post_data_json)
                    await route.fulfill(status=500,content_type="application/json",body='{"error":"synthetic failed write"}')
                else: await route.continue_()
            await a.route("**/api/page",reject)
            await edit(a,"Unsaved close draft")
            await a.keyboard.press("Control+s")
            await expect(a.locator("#save-state")).to_have_text("Not saved")
            before=len(writes);dialog=asyncio.Event()
            async def dismiss(d):
                assert d.type=="beforeunload",d.type
                await d.dismiss();dialog.set()
            a.on("dialog",dismiss)
            await a.close(run_before_unload=True)
            await asyncio.wait_for(dialog.wait(),8)
            assert not a.is_closed()
            assert "Unsaved close draft" in await a.evaluate("collector.state.page.body")
            assert len(writes)==before
            assert "Unsaved close draft" not in (vault/"A.md").read_text()
            print("PASS canceled browser close after failed save keeps draft, sends no hidden close write, no false Saved",flush=True)
            await a.unroute("**/api/page",reject)
            await a.keyboard.press("Control+s")
            await saved(a)
            assert "Unsaved close draft" in (vault/"A.md").read_text()
            assert not errors,errors
        finally:
            await context.close()
            proc.terminate()
            try: proc.wait(timeout=5)
            except subprocess.TimeoutExpired: proc.kill();proc.wait()

async def main():
    p=argparse.ArgumentParser()
    p.add_argument("binary",type=Path)
    p.add_argument("--chromium",type=Path)
    args=p.parse_args()
    async with async_playwright() as pw:
        opts={"headless":True}
        if args.chromium:opts["executable_path"]=str(args.chromium.resolve())
        browser=await pw.chromium.launch(**opts)
        try:await check(browser,args.binary.resolve())
        finally:await browser.close()
if __name__=="__main__":asyncio.run(main())
