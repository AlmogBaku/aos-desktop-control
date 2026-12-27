"""Runs inside the image, against the real browser and a page served from this process:
tools/test-browser.sh"""

import asyncio
import json
import unittest

import aiohttp
from aiohttp import web

import service

PAGE = """<!doctype html><title>Fixture</title>
<h1 id=h>Hello</h1>
<label>Name <input id=n></label>
<label>Secret <input type=password id=p value="hunter2: x"></label>
<select aria-label=Colour><option value=r>Red<option value=b>Blue</select>
<button onclick="h.textContent='Saved '+n.value">Save</button>
<a href=/popup target=_blank>Sign in</a>
<div style="height:3000px"></div>"""


class MaskTest(unittest.TestCase):
    def test_hides_only_the_secret_value(self):
        text = '- textbox "A" [ref=e1]: "a: b"\n- textbox "B" [ref=e2]:\n  - text: a\n- heading "a"\n- text: abc'
        self.assertEqual(
            service.mask(text, ["a: b", "a"]),
            '- textbox "A" [ref=e1]: ••••\n- textbox "B" [ref=e2]:\n  - text: ••••\n- heading "a"\n- text: abc',
        )


class ServiceTest(unittest.IsolatedAsyncioTestCase):
    async def asyncSetUp(self):
        async def page(request):
            r = web.Response(text=PAGE, content_type="text/html")
            if request.path == "/login":
                r.set_cookie("sid", "abc")  # no expiry: a session cookie
            if request.path == "/who":
                r.text = "<title>who</title><p>sid=" + request.cookies.get("sid", "none")
            return r

        site = web.Application()
        site.router.add_get("/{any:.*}", page)
        self.site = web.AppRunner(site)
        await self.site.setup()
        tcp = web.TCPSite(self.site, "127.0.0.1", 0)
        await tcp.start()
        self.base = f"http://127.0.0.1:{self.site.addresses[0][1]}"

        app = web.Application()
        app.cleanup_ctx.append(service.life)
        app.add_routes([web.post("/act", service.act), web.get("/view", service.view)])
        self.app = web.AppRunner(app)
        await self.app.setup()
        tcp = web.TCPSite(self.app, "127.0.0.1", 0)
        await tcp.start()
        self.api = f"http://127.0.0.1:{self.app.addresses[0][1]}"
        self.http = aiohttp.ClientSession()

    async def asyncTearDown(self):
        await self.http.close()
        await self.app.cleanup()
        await self.site.cleanup()

    async def act(self, action, **args):
        async with self.http.post(self.api + "/act", json={"action": action, **args}) as r:
            self.assertEqual(r.status, 200)
            return await r.json()

    async def ref(self, label):
        text = (await self.act("read"))["text"]
        line = next(x for x in text.split("\n") if label in x and "[ref=" in x)
        return line.split("[ref=")[1].split("]")[0]

    async def test_agent_actions(self):
        self.assertIn("not open", (await self.act("read"))["error"])
        self.assertIn("http", (await self.act("open", url="file:///etc/passwd"))["error"])
        self.assertEqual((await self.act("open", url=self.base))["title"], "Fixture")
        text = (await self.act("read"))["text"]
        self.assertIn("••••", text)
        self.assertNotIn("hunter2", text)
        self.assertNotIn("error", await self.act("type", ref=await self.ref('textbox "Name"'), text="Ada"))
        self.assertNotIn("error", await self.act("select", ref=await self.ref("Colour"), values=["Blue"]))
        self.assertNotIn("error", await self.act("scroll", direction="down"))
        self.assertNotIn("error", await self.act("click", ref=await self.ref('button "Save"')))
        self.assertIn("Saved Ada", (await self.act("read"))["text"])
        self.assertGreater(len((await self.act("screenshot"))["image"]), 1000)
        # A sign-in window becomes the current tab; closing it goes back.
        await self.act("click", ref=await self.ref("Sign in"))
        tabs = await self.act("tabs", do="list")
        self.assertTrue(tabs["url"].endswith("/popup"), tabs)
        await self.act("tabs", do="close", index=1)
        self.assertEqual((await self.act("tabs", do="list"))["url"], self.base + "/")

    async def test_person_takes_over_the_same_page(self):
        await self.act("open", url=self.base)
        await self.act("type", ref=await self.ref('textbox "Name"'), text="Ada")
        async with self.http.ws_connect(self.api + "/view") as ws:
            got = {}
            while "frame" not in got:  # a still page must show without any change on it
                m = await ws.receive(timeout=10)
                got["frame" if m.type == aiohttp.WSMsgType.BINARY else "state"] = m.data
            self.assertTrue(json.loads(got["state"])["running"])
            box = await self.app.app[service.BROWSER].page.locator("#n").bounding_box()
            w, h = self.app.app[service.BROWSER].size
            x, y = (box["x"] + box["width"] - 4) / w, (box["y"] + 5) / h
            for ev in ("down", "up"):
                await ws.send_json({"type": "mouse", "ev": ev, "x": x, "y": y})
            for ev in ("down", "up"):
                await ws.send_json({"type": "key", "ev": ev, "key": "End"})
            for key in ("!", "ש"):
                for ev in ("down", "up"):
                    await ws.send_json({"type": "key", "ev": ev, "key": key})
            await ws.send_json({"type": "text", "text": "ok"})
            for _ in range(50):
                text = (await self.act("read"))["text"]
                if "Ada!שok" in text:
                    break
                await asyncio.sleep(0.1)
            self.assertIn("Ada!שok", text)

    async def test_login_and_identity_survive_a_stop(self):
        browser = self.app.app[service.BROWSER]
        js = "() => [navigator.userAgent, screen.width, navigator.hardwareConcurrency].join()"
        await self.act("open", url=self.base + "/login")
        before = await browser.page.evaluate(js)
        async with browser.lock:
            await browser.stop()
        self.assertIn("not open", (await self.act("read"))["error"])
        await self.act("open", url=self.base + "/who")
        self.assertIn("sid=abc", (await self.act("read"))["text"])
        self.assertEqual(await browser.page.evaluate(js), before)


if __name__ == "__main__":
    unittest.main()
