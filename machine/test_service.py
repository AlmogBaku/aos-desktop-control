"""Runs inside the image, against the real browser and a page served from this process:
tools/test-machine.sh"""

import json
import shutil
import unittest

import aiohttp
from aiohttp import web

import service

PAGE = """<!doctype html><title>Fixture</title>
<h1 id=h>Hello</h1><script>var shop = {id: "s1"}</script>
<label>Name <input id=n></label>
<label>Secret <input type=password id=p value="hunter2: x"></label>
<select aria-label=Colour><option value=r>Red<option value=b>Blue</select>
<button onclick="h.textContent='Saved '+n.value">Save</button>
<button onclick="h.textContent='Answer '+confirm('Sure?')">Clear</button>
<a href=/popup target=_blank>Sign in</a>
<button onclick="fetch('/api/order?n=1',{method:'POST',body:pin.value,headers:{authorization:'Bearer t1'}}).then(r=>r.text()).then(t=>o.textContent=t);Promise.reject(Error('boom'))">Order</button>
<p id=o></p><label>Pin <input id=pin></label>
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
            if request.path == "/wide":
                r.set_cookie("wide", "1", domain="shop.localhost")
            if request.path.startswith("/api/"):
                self.got.append(request)
                return web.json_response({"message": "sold out"}, status=409)
            if request.path == "/who":
                r.text = "<title>who</title><p>sid=" + request.cookies.get("sid", "none")
            return r

        self.got = []
        site = web.Application()
        site.router.add_route("*", "/{any:.*}", page)
        self.site = web.AppRunner(site)
        await self.site.setup()
        tcp = web.TCPSite(self.site, "127.0.0.1", 0)
        await tcp.start()
        self.base = f"http://127.0.0.1:{self.site.addresses[0][1]}"

        service.SECRET = "test"
        self.app = web.AppRunner(service.application())
        await self.app.setup()
        tcp = web.TCPSite(self.app, "127.0.0.1", 0)
        await tcp.start()
        self.api = f"http://127.0.0.1:{self.app.addresses[0][1]}"
        self.http = aiohttp.ClientSession(headers={"Authorization": "Bearer test"})

    async def asyncTearDown(self):
        await self.http.close()
        await self.app.cleanup()
        await self.site.cleanup()
        shutil.rmtree(service.WORK / "profile", ignore_errors=True)  # each test gets a new browser

    async def start(self, path, state=None):
        async with self.http.post(self.api + "/start", json={"url": self.base + path, "state": state}) as r:
            return await r.json()

    async def act(self, action, **args):
        async with self.http.post(self.api + "/act", json={"action": action, **args}) as r:
            self.assertEqual(r.status, 200)
            return await r.json()

    async def ref(self, label):
        text = (await self.act("read"))["text"]
        line = next(x for x in text.split("\n") if label in x and "[ref=" in x)
        return line.split("[ref=")[1].split("]")[0]

    async def test_agent_actions(self):
        self.assertEqual((await self.start("/"))["title"], "Fixture")
        self.assertIn("http", (await self.act("open", url="file:///etc/passwd"))["error"])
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

    async def secret(self, name, value, site):
        async with self.http.put(f"{self.api}/secrets/{name}", params={"site": site}, data=value) as r:
            return await r.json()

    async def order(self):
        """Presses Order. On a busy machine its request comes late, and then the next answer tells it."""
        said = (await self.act("click", ref=await self.ref('button "Order"')))["news"]
        for _ in range(20):
            if "sold out" in str(said) and "+ " in str(said):
                break
            said += (await self.act("key", key="Shift"))["news"]
        return "\n".join(said)

    async def test_an_action_says_what_it_did(self):
        await self.start("/")
        await self.act("read")
        saved = "\n".join((await self.act("click", ref=await self.ref('button "Save"')))["news"])
        self.assertRegex(saved, r"(?m)^\+.*Saved")
        self.assertNotIn("Colour", saved)
        self.assertNotIn("request:", saved)
        await self.act("type", ref=await self.ref('textbox "Pin"'), text="77")
        ordered = await self.order()
        self.assertNotIn("Pin", ordered)
        for part in ("POST " + self.base + "/api/order?n=1 -> 409", "sent: 77", "sold out", "page error: boom", "+"):
            self.assertIn(part, ordered)
        self.assertEqual((await self.act("key", key="Shift"))["news"], ["Nothing changed on the page yet."])

    async def test_a_secret_goes_only_to_its_site_and_is_never_shown(self):
        await self.start("/")
        self.assertIn("error", await self.secret("pin", "s3cret pass", "shop"))
        await self.secret("pin", "s3cret pass\n", "https://shop.example/login")
        pin = await self.ref('textbox "Pin"')
        self.assertIn("https://shop.example", (await self.act("type", ref=pin, secret="pin"))["error"])
        self.assertIn("no secret", (await self.act("type", ref=pin, secret="other"))["error"])
        await self.secret("pin", "s3cret pass\n", self.base)
        said = [await self.act("type", ref=pin, secret="pin"), await self.order()]
        said += [await self.act("read"), await self.act("js", code="const v = document.querySelector('#pin').value; return [v, encodeURIComponent(v)]")]
        self.assertIn("••••", said[-1]["text"])
        self.assertIn("sent: ••••", str(said))
        self.assertNotIn("s3cret", str(said))
        self.assertEqual(await self.app.app[service.BROWSER].page.evaluate("document.querySelector('#pin').value"), "s3cret pass")

    async def test_a_request_is_told_also_when_it_is_packed_or_holds_a_file(self):
        await self.start("/")
        packed = """const s = new Blob(['{"item":"shirt","pass":"hunter2: x"}']).stream().pipeThrough(new CompressionStream('gzip'));
            await fetch('/api/packed', {method: 'POST', body: await new Response(s).arrayBuffer()}); return 'done'"""
        form = """const f = new FormData(); f.append('title', 'My file'); f.append('file', new Blob([new Uint8Array([137, 0, 255])]), 'a.png');
            await fetch('/api/form', {method: 'POST', body: f}); return 'done'"""
        long = "await fetch('/api/long', {method: 'POST', body: 'x'.repeat(5000) + 'end'}); return 'done'"
        for code, parts in (packed, ['sent: {"item":"shirt","pass":"••••"}']), (form, ["My file", "a.png"]), (long, ["xend"]):
            got = await self.act("js", code=code)
            self.assertEqual(got.get("text"), "done", got)
            for part in [*parts, "-> 409", "sold out"]:
                self.assertIn(part, "\n".join(got["news"]))

    async def test_js_answers_with_more_than_json(self):
        await self.start("/")
        code = """const a = {n: 1, big: 10n, map: new Map([["k", new Set([1, 2])]]), head: new Headers({x: "y"}), bytes: new Uint8Array([7]),
            when: new Date(0), item: document.querySelector('#o'), same: [1]}; a.self = a; a.again = a.same;
            a.error = Object.assign(new TypeError("bad"), {code: 5}); return a"""
        got = json.loads((await self.act("js", code=code))["text"])
        error = got.pop("error")
        self.assertEqual((error["name"], error["message"], error["code"]), ("TypeError", "bad", 5))
        self.assertEqual(got, {"n": 1, "big": "10", "map": {"k": [1, 2]}, "head": {"x": "y"}, "bytes": [7], "when": "1970-01-01T00:00:00.000Z",
                               "item": '<p id="o"></p>', "same": [1], "self": "[circular]", "again": [1]})
        self.assertIn('{"code":5}', (await self.act("js", code="throw {code: 5}"))["error"])
        self.assertIn("TypeError: bad", (await self.act("js", code="throw new TypeError('bad')"))["error"])
        self.assertEqual((await self.act("js", code="1"))["text"], "null")

    async def test_back_leaves_a_page_and_a_pop_up(self):
        await self.start("/")
        browser = self.app.app[service.BROWSER]

        async def back():
            async with self.http.post(self.api + "/back") as r:
                self.assertEqual(await r.json(), {})

        await back()  # nothing before it: not the empty page that the browser starts with
        self.assertEqual(browser.page.url, self.base + "/")
        await browser.page.goto(self.base + "/who")
        await back()
        self.assertEqual(browser.page.url, self.base + "/")
        async with browser.context.expect_page():
            await browser.page.click("text=Sign in")
        await browser.page.wait_for_url("**/popup")
        await back()
        self.assertEqual([p.url for p in browser.context.pages], [self.base + "/"])

    async def test_what_a_person_sent_is_not_told(self):
        await self.start("/")
        page = self.app.app[service.BROWSER].page
        send = "() => fetch('/api/login', {method: 'POST', body: document.querySelector('#p').value}).then(r => r.status)"
        await page.fill("#p", "their pass")
        await page.evaluate(send)
        async with self.http.get(self.api + "/state?address") as r:  # the server asks this when they hand back
            self.assertEqual(r.status, 200)
        await page.evaluate(send)  # one that was late
        await page.fill("#p", "")
        said = str(await self.act("key", key="Shift"))
        self.assertEqual(said.count("/api/login"), 1)
        self.assertIn("sent: ••••", said)
        self.assertNotIn("their pass", said)

    async def test_js_and_one_part_of_the_page(self):
        await self.start("/")
        self.assertEqual((await self.act("js", code="const r = await fetch('/api/x'); return r.status // done"))["text"], "409")
        self.assertIn("nope", (await self.act("js", code="throw Error('nope')"))["error"])
        plays = """return document.createElement('video').canPlayType('video/mp4; codecs="avc1.42E01E, mp4a.40.2"')"""
        self.assertEqual((await self.act("js", code=plays))["text"], "probably")  # most videos on the web
        part = (await self.act("read", ref=await self.ref("Colour")))["text"]
        self.assertIn("Blue", part)
        self.assertNotIn("Save", part)
        self.assertNotIn("error", await self.act("select", ref=part.split("[ref=")[1].split("]")[0], values=["Blue"]))

    async def test_js_reaches_the_variables_of_the_page(self):
        await self.start("/")
        self.assertEqual((await self.act("js", code="return [typeof shop, window.wrappedJSObject.shop.id]"))["text"], '["undefined","s1"]')

    async def test_several_steps_are_told_at_once(self):
        await self.start("/")
        name, colour, save = [await self.ref(x) for x in ('textbox "Name"', "Colour", 'button "Save"')]
        self.assertEqual(await self.act("type", more=True, ref=name, text="Ada"), {})
        self.assertEqual(await self.act("select", more=True, ref=colour, values=["Blue"]), {})
        self.assertEqual(await self.act("click", more=True, ref=save), {})
        news = "\n".join((await self.act("news"))["news"])
        for part in ("Ada", "Blue", "Saved Ada"):
            self.assertRegex(news, rf"(?m)^\+.*{part}")
        # A field that was secret at an earlier step stays hidden, and a question stops the step.
        await self.secret("pin", "s3cret pass", self.base)
        await self.act("type", more=True, ref=await self.ref('textbox "Pin"'), secret="pin")
        await self.act("click", more=True, ref=await self.ref('button "Order"'))
        self.assertNotIn("s3cret", str(await self.act("news")) + str(await self.act("key", key="Shift")))
        self.assertIn("Sure?", (await self.act("click", more=True, ref=await self.ref("Clear")))["error"])
        self.assertIn("Sure?", (await self.act("news"))["error"])

    async def test_a_login_is_saved_and_loaded(self):
        browser = self.app.app[service.BROWSER]
        await self.start("/login")
        await browser.page.evaluate("localStorage.setItem('a', 'b')")
        await self.order()
        self.assertIn("shop.curl", (await self.act("login", do="save", file="shop"))["text"])
        self.assertIn("error", await self.act("login", do="save", file="../shop"))
        curl = (service.DOWNLOADS / "shop.curl").read_text().split("\n")
        sends = {json.loads(x.removeprefix("header = ")) for x in curl if x.startswith("header = ")}
        agent = await browser.page.evaluate("navigator.userAgent")
        self.assertEqual(sends, {"Cookie: sid=abc", "authorization: Bearer t1", "User-Agent: " + agent})
        await browser.context.clear_cookies()
        await browser.page.evaluate("localStorage.clear()")
        await self.act("open", url=self.base + "/who")
        self.assertIn("sid=none", (await self.act("read"))["text"])
        self.assertNotIn("error", await self.act("login", do="load", file="shop"))
        self.assertIn("sid=abc", (await self.act("read"))["text"])
        self.assertEqual(await browser.page.evaluate("localStorage.getItem('a')"), "b")
        await self.act("js", code="await fetch('/api/x')")
        self.assertEqual(self.got[-1].headers.get("Authorization"), "Bearer t1")
        await self.act("open", url=self.base.replace("127.0.0.1", "localhost") + "/")
        self.assertIn(self.base, (await self.act("login", do="load", file="shop"))["error"])

    async def test_a_saved_login_holds_the_whole_site_and_no_other(self):
        browser = self.app.app[service.BROWSER]
        at = lambda host, path: self.base.replace("127.0.0.1", host) + path
        await self.start("/")
        for host, path in (("other.localhost", "/login"), ("login.shop.localhost", "/login"), ("www.shop.localhost", "/wide")):
            await self.act("open", url=at(host, path))
        await browser.page.evaluate("sessionStorage.setItem('step', '2')")
        await self.act("login", do="save", file="shop")
        saved = json.loads((service.DOWNLOADS / "shop.json").read_text())
        self.assertEqual({(c["name"], c["domain"]) for c in saved["cookies"]}, {("sid", "login.shop.localhost"), ("wide", ".shop.localhost")})
        self.assertNotIn("sid", (service.DOWNLOADS / "shop.curl").read_text())  # a request to www. does not send it
        await browser.context.clear_cookies()
        await browser.page.evaluate("sessionStorage.clear()")
        self.assertNotIn("error", await self.act("login", do="load", file="shop"))
        self.assertEqual(await browser.page.evaluate("sessionStorage.getItem('step')"), "2")
        await self.act("open", url=at("login.shop.localhost", "/who"))
        self.assertIn("sid=abc", (await self.act("read"))["text"])

    async def test_a_question_of_the_page_waits_for_an_answer(self):
        browser = self.app.app[service.BROWSER]
        await self.start("/")
        self.assertIn("asks nothing", (await self.act("answer", yes=True))["error"])
        for yes in (False, True):
            self.assertIn("Sure?", (await self.act("click", ref=await self.ref("Clear")))["error"])
            self.assertIn("Sure?", (await self.act("read"))["error"])
            self.assertIn("Answer " + str(yes).lower(), str((await self.act("answer", yes=yes))["news"]))
        self.assertIn("Sure?", (await self.act("click", ref=await self.ref("Clear")))["error"])
        await browser.question.dismiss()  # as a person's click on Cancel
        self.assertIn("Answer false", (await self.act("read"))["text"])
        # A tab closed with its question open takes the question with it.
        await self.act("click", ref=await self.ref("Sign in"))
        await self.act("open", url=self.base + "/")
        self.assertIn("Sure?", (await self.act("click", ref=await self.ref("Clear")))["error"])
        await browser.page.close()
        self.assertIn("Answer false", (await self.act("read"))["text"])

    async def test_login_and_identity_move_to_another_browser(self):
        browser = self.app.app[service.BROWSER]
        js = "() => [navigator.userAgent, screen.width, navigator.hardwareConcurrency].join()"
        await self.start("/login")
        await browser.page.evaluate("localStorage.setItem('a', 'b')")
        before = await browser.page.evaluate(js)
        async with self.http.get(self.api + "/state") as r:
            state = await r.json()
        async with self.http.get(self.api + "/state?address") as r:
            self.assertEqual({k: v for k, v in (await r.json()).items() if k != "identity"}, {"url": state["url"]})
        async with browser.lock:
            await browser.stop()
        shutil.rmtree(service.WORK / "profile")
        await self.start("/who", state)
        self.assertIn("sid=abc", (await self.act("read"))["text"])
        self.assertEqual(len((await self.act("tabs", do="list"))["tabs"]), 1)  # nothing covers the page
        self.assertEqual(await browser.page.evaluate(js), before)

    async def test_a_page_without_the_secret_gets_nothing(self):
        for method, path in (("get", "/state"), ("post", "/act"), ("get", "/records")):
            async with aiohttp.request(method, self.api + path) as r:
                self.assertEqual(r.status, 401)


if __name__ == "__main__":
    unittest.main()
