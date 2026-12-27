"""One agent's browser, served to the recorder on a Unix socket (API.md §10).

POST /act   {"action": ..., ...} -> {"url", "title", ...} or {"error": "..."}
GET  /view  WebSocket: JPEG frames and {"type": "state"} out, a person's input events in.

Who may act is the recorder's decision, not this file's. Input and page content are never logged.
"""

import asyncio
import base64
import json
import os
import re
import time
import traceback
from pathlib import Path

from aiohttp import WSMsgType, web
from camoucat.async_api import AsyncCamoucat
from camoucat.utils import launch_options
from playwright.async_api import Error as PlaywrightError

SOCKET = Path(os.environ.get("BROWSER_SOCKET", "/run/aos/shared/browser.sock"))
PROFILE = Path(os.environ.get("BROWSER_PROFILE", "/profile"))
IDLE_SECONDS = float(os.environ.get("BROWSER_IDLE_MINUTES", "30")) * 60
INPUT_TIMEOUT_MS = 8_000  # a person who takes over waits for the running action, so keep it short
LOAD_TIMEOUT_MS = 15_000
MAX_SNAPSHOT = 40_000
SECRET_FIELDS = 'input[type=password], input[autocomplete*="password"], input[autocomplete="one-time-code"]'


class Refused(Exception):
    """A problem the agent can act on; its text goes back to the agent."""


def mask(snapshot: str, secrets: list[str]) -> str:
    """Hide the values of secret fields: any snapshot line whose value is exactly one of them."""
    values = {" ".join(s.split()) for s in secrets if s.strip()}
    if not values:
        return snapshot
    values |= {json.dumps(v, ensure_ascii=False) for v in values} | {"'" + v.replace("'", "''") + "'" for v in values}

    def line(text: str) -> str:
        for cut in re.finditer(": ", text):
            if " ".join(text[cut.end():].split()) in values:
                return text[: cut.end()] + "••••"
        return text

    return "\n".join(line(t) for t in snapshot.split("\n"))


def write_private(path: Path, value) -> None:
    tmp = path.with_suffix(".tmp")
    tmp.write_text(json.dumps(value))
    tmp.chmod(0o600)
    tmp.replace(path)


class Browser:
    def __init__(self):
        self.launcher = None
        self.context = None
        self.page = None
        self.lock = asyncio.Lock()
        self.cast_lock = asyncio.Lock()
        self.cast_page = None
        self.frame = None
        self.size = (1280, 800)  # of the page, which the picture may show smaller
        self.viewers: set[asyncio.Event] = set()
        self.used = time.monotonic()

    # -- life cycle ---------------------------------------------------------------------------

    def _options(self) -> dict:
        """The agent's identity: made once per browser version, then reused, so sites see one machine."""
        path, version = PROFILE / "identity.json", (Path.home() / ".cache/camoucat/config.json").read_text()
        if path.exists() and (saved := json.loads(path.read_text()))["version"] == version:
            return saved["options"]
        (PROFILE / "fontconfig").mkdir(exist_ok=True)  # the image links the launcher's font set here
        # The host's real system and stable canvas output: random output on every read is itself a tell.
        options = launch_options(headless=True, os="linux", canvas_noise=False, window=(1280, 800), i_know_what_im_doing=True)
        write_private(path, {"version": version, "options": options})
        return options

    async def start(self):
        if self.context:
            return
        options = {**await asyncio.to_thread(self._options), "user_data_dir": str(PROFILE / "firefox")}
        self.launcher = AsyncCamoucat(from_options=options, persistent_context=True, i_know_what_im_doing=True)
        context = await self.launcher.__aenter__()
        context.set_default_timeout(INPUT_TIMEOUT_MS)
        # Firefox forgets session cookies when it stops, and many logins are only that.
        cookies = PROFILE / "session-cookies.json"
        if cookies.exists():
            await context.add_cookies(json.loads(cookies.read_text()))
        context.on("page", self._adopt)
        context.on("close", lambda _: self._closed())
        self.context = context
        self._adopt(context.pages[0] if context.pages else await context.new_page())

    async def stop(self):
        if not self.context:
            return
        await self.save_cookies()
        launcher = self.launcher
        self._closed()
        await launcher.__aexit__(None, None, None)

    def _closed(self):
        self.context = self.page = self.cast_page = self.frame = None
        self._notify()

    async def save_cookies(self):
        cookies = [c for c in await self.context.cookies() if c.get("expires", -1) == -1]
        write_private(PROFILE / "session-cookies.json", cookies)

    def _adopt(self, page):
        """The newest tab is the active one (a login pop-up must be seen); closing it goes back."""
        self.page = page
        page.on("close", self._tab_closed)
        page.on("framenavigated", lambda f: f == page.main_frame and self._notify())
        self._spawn(self.recast())

    def _tab_closed(self, page):
        if self.context and page == self.page:
            self.page = self.context.pages[-1] if self.context.pages else None
            self._spawn(self.recast())

    _tasks: set = set()

    def _spawn(self, coro):
        task = asyncio.ensure_future(coro)
        self._tasks.add(task)
        task.add_done_callback(lambda t: (self._tasks.discard(t), t.cancelled() or t.exception()))

    async def housekeeping(self):
        while True:
            await asyncio.sleep(min(30, IDLE_SECONDS))
            try:
                async with self.lock:
                    if self.context and time.monotonic() - self.used > IDLE_SECONDS:
                        await self.stop()
                    elif self.context:
                        await self.save_cookies()
            except (PlaywrightError, OSError) as e:
                print("housekeeping:", type(e).__name__)

    # -- live picture -------------------------------------------------------------------------

    def _notify(self):
        for event in self.viewers:
            event.set()

    def _on_frame(self, frame):
        self.frame, self.size = frame["data"], (frame["viewportWidth"], frame["viewportHeight"])
        self._notify()

    async def recast(self):
        """Stream the active tab while somebody watches, and nothing otherwise."""
        async with self.cast_lock:
            want = self.page if self.viewers else None
            if want is self.cast_page:
                return
            old, self.cast_page = self.cast_page, None
            if old and not old.is_closed():
                await old.screencast.stop()
            self.frame = None
            if want:
                self.size = w, h = await want.evaluate("() => [innerWidth, innerHeight]")
                await want.screencast.start(on_frame=self._on_frame, quality=60, size={"width": w, "height": h})
                self.cast_page = want
                if self.frame is None:  # a still page sends no frame by itself
                    self.frame = await want.screenshot(type="jpeg", quality=60, scale="css")
            self._notify()

    async def state(self) -> dict:
        page = self.page
        try:
            return {"running": bool(page), "url": page.url if page else "", "title": await page.title() if page else ""}
        except PlaywrightError:  # mid-navigation
            return {"running": True, "url": page.url, "title": ""}

    # -- the agent's actions ------------------------------------------------------------------

    async def act(self, a: dict) -> dict:
        self.used = time.monotonic()
        name = a.get("action")
        handler = getattr(self, f"do_{name}", None)
        if not handler:
            raise Refused(f"unknown action {name!r}")
        if name == "open":
            await self.start()
        elif not self.page:
            raise Refused("the browser is not open: call browser_open first")
        extra = await handler(a) or {}
        state = await self.state()
        return {"url": state["url"], "title": state["title"], **extra}

    def _ref(self, a):
        if not re.fullmatch(r"(f\d+)?e\d+", a.get("ref") or ""):
            raise Refused("ref must come from browser_read, for example e12")
        return self.page.locator(f"aria-ref={a['ref']}")

    async def do_open(self, a):
        url = a.get("url") or ""
        if not re.match(r"https?://", url):
            raise Refused("url must start with http:// or https://")
        if not self.page:
            await self.context.new_page()
        await self.page.goto(url, wait_until="commit", timeout=LOAD_TIMEOUT_MS)
        await self._settle()

    async def _settle(self):
        """Give a page that is loading a moment; a slow page is still usable, so never fail on it."""
        await asyncio.sleep(0.4)
        try:
            await self.page.wait_for_load_state("domcontentloaded", timeout=5_000)
        except PlaywrightError:
            pass

    async def _secrets(self) -> list[str]:
        out = []
        for frame in self.page.frames:
            try:
                out += await frame.locator(SECRET_FIELDS).evaluate_all("els => els.map(e => e.value)")
            except PlaywrightError:
                if not frame.is_detached():
                    raise Refused("the page is still changing: read it again")
        return out

    async def do_read(self, a):
        secrets = await self._secrets()
        text = await self.page.aria_snapshot(mode="ai")
        text = mask(text, secrets + await self._secrets())
        if len(text) > MAX_SNAPSHOT:
            text = text[:MAX_SNAPSHOT] + "\n[cut: the page is longer than this]"
        return {"text": text}

    async def do_click(self, a):
        await self._ref(a).click()
        await self._settle()

    async def do_type(self, a):
        field, text = self._ref(a), a.get("text") or ""
        await field.fill("" if len(text) <= 150 else text)
        if len(text) <= 150:
            await field.press_sequentially(text, delay=25)
        if a.get("submit"):
            await field.press("Enter")
            await self._settle()

    async def do_key(self, a):
        await self.page.keyboard.press(a.get("key") or "")
        await self._settle()

    async def do_select(self, a):
        await self._ref(a).select_option(a.get("values") or [])

    async def do_scroll(self, a):
        await self.page.mouse.wheel(0, -600 if a.get("direction") == "up" else 600)
        await asyncio.sleep(0.3)

    async def do_tabs(self, a):
        pages, i = self.context.pages, a.get("index")
        if a.get("do") in ("switch", "close"):
            if not isinstance(i, int) or not 0 <= i < len(pages):
                raise Refused("no tab with that index")
            if a["do"] == "close":
                await pages[i].close()
            else:
                self.page = pages[i]
                await self.page.bring_to_front()
                await self.recast()
        return {"tabs": [{"index": n, "url": p.url, "active": p == self.page} for n, p in enumerate(self.context.pages)]}

    async def do_screenshot(self, a):
        shot = await self.page.screenshot(type="jpeg", quality=70, scale="css")
        return {"image": base64.b64encode(shot).decode()}

    # -- a person's input --------------------------------------------------------------------

    async def person(self, e: dict):
        page = self.page
        if not page:
            return
        self.used = time.monotonic()
        kind, ev = e.get("type"), e.get("ev")
        if kind == "mouse":
            await page.mouse.move(e["x"] * self.size[0], e["y"] * self.size[1])  # 0..1 of the picture
            if ev == "down":
                await page.mouse.down(button=e.get("button", "left"), click_count=e.get("count", 1))
            elif ev == "up":
                await page.mouse.up(button=e.get("button", "left"), click_count=e.get("count", 1))
        elif kind == "wheel":
            await page.mouse.wheel(e.get("dx", 0), e.get("dy", 0))
        elif kind == "text":
            await page.keyboard.insert_text(e["text"])
        elif kind == "key":
            try:
                await (page.keyboard.up if ev == "up" else page.keyboard.down)(e["key"])
            except PlaywrightError:  # a letter outside the US layout, such as Hebrew
                if ev == "down" and len(e["key"]) == 1:
                    await page.keyboard.insert_text(e["key"])


BROWSER = web.AppKey("browser", Browser)


async def act(request: web.Request) -> web.Response:
    browser: Browser = request.app[BROWSER]
    body = await request.json()
    async with browser.lock:
        try:
            return web.json_response(await browser.act(body))
        except Refused as e:
            return web.json_response({"error": str(e)})
        except PlaywrightError as e:
            # Playwright's call log repeats the arguments, so only its first line goes back.
            return web.json_response({"error": e.message.split("\n")[0][:300]})
        except Exception as e:  # the launcher's own errors: the agent gets an answer, the operator the detail
            traceback.print_exc()
            return web.json_response({"error": f"the browser failed ({type(e).__name__})"})


async def view(request: web.Request) -> web.WebSocketResponse:
    browser: Browser = request.app[BROWSER]
    ws = web.WebSocketResponse(heartbeat=20, max_msg_size=64 * 1024)
    await ws.prepare(request)
    changed = asyncio.Event()
    changed.set()

    async def send():
        last_state = last_frame = None
        while True:
            await changed.wait()
            changed.clear()
            if (state := await browser.state()) != last_state:
                await ws.send_json({"type": "state", **state})
                last_state = state
            frame = browser.frame
            if frame is not None and frame is not last_frame:
                await ws.send_bytes(frame)  # waits for a slow viewer, who then gets the newest frame
                last_frame = frame

    browser.viewers.add(changed)
    sender = asyncio.ensure_future(send())
    browser._spawn(browser.recast())
    try:
        async for msg in ws:
            if msg.type == WSMsgType.TEXT:
                try:
                    await browser.person(json.loads(msg.data))
                except (PlaywrightError, ValueError, KeyError, TypeError) as e:
                    print("input dropped:", type(e).__name__)
    finally:
        sender.cancel()
        browser.viewers.discard(changed)
        browser._spawn(browser.recast())
    return ws


async def life(app: web.Application):
    app[BROWSER] = browser = Browser()
    keeper = asyncio.ensure_future(browser.housekeeping())
    yield
    keeper.cancel()
    async with browser.lock:
        await browser.stop()


def main():
    os.umask(0o007)  # the socket is for the recorder's group and nobody else
    SOCKET.unlink(missing_ok=True)
    app = web.Application(client_max_size=1 << 20)
    app.cleanup_ctx.append(life)
    app.add_routes([web.post("/act", act), web.get("/view", view)])
    web.run_app(app, path=str(SOCKET), access_log=None, print=None, shutdown_timeout=2)


if __name__ == "__main__":
    main()
