"""What runs inside a machine: the browser, and in screen mode the display, sound and Selkies.

Every request carries "Authorization: Bearer <MACHINE_SECRET>"; a page in this browser has no way to know it.

GET  /health   answers once this service runs
POST /start    {"state": ..., "url": ...} -> {"url", "title"}: starts the browser with a saved state
GET  /state    -> the state to start another machine with: identity, cookies, site storage, address;
                 with ?address, no cookies and storage
POST /zoom   {"percent": ...}: how large the browser on the screen draws everything
POST /toolbar {"show": ...}: the browser on the screen with its tabs and address bar, or only the page
POST /act      {"action": ..., ...} -> {"url", "title", ...} or {"error": "..."}
PUT  /secrets/<name>?site=https://...   a value that browser_type can put into that site's fields; kept in memory only
GET  /files    -> {"files": [{"name", "size"}]}: the browser's folder, the newest last
GET  /files/<name>, PUT /files/<name>: one file's bytes
GET  /records  WebSocket to the recorder extension: commands in, records out

Who may act is the server's decision, not this file's. Input and page content are never logged.
"""

import asyncio
import base64
import difflib
import hmac
import json
import os
import re
import secrets
import signal
import traceback
import zlib
from contextlib import asynccontextmanager
from pathlib import Path
from urllib.parse import quote, quote_plus, urlsplit

from aiohttp import WSMsgType, web
from camoucat.async_api import AsyncCamoucat
from camoucat import utils as camoucat
from playwright.async_api import Error as PlaywrightError
from playwright.async_api import TimeoutError as PlaywrightTimeout

SECRET = os.environ.pop("MACHINE_SECRET", "")  # popped: nothing started from here may inherit it
SCREEN = os.environ.get("MACHINE_MODE") == "screen"
FEATURES = set(os.environ.get("MACHINE_FEATURES", "").split(","))
WORK = Path("/tmp/home")
DOWNLOADS = WORK / "Downloads"
TOOLS = Path("/opt/venv/libexec/selkies")
SIZE = (1366, 768)
INPUT_TIMEOUT_MS = 8_000
LOAD_TIMEOUT_MS = 15_000
MAX_SNAPSHOT = 40_000
MAX_CHANGES = 4_000  # characters; past this the agent had better read the page
MAX_BODIES = 8_000  # characters; the requests in one answer share them
ANSWER_S = 3  # how long an action waits for the answers to what it made the page ask
SCRIPT_S = 30
DATA = {"xhr", "fetch", "document"}
SECRET_FIELDS = 'input[type=password], input[autocomplete*="password"], input[autocomplete="one-time-code"]'


# A machine has no graphics card. The launcher would find that out by starting a browser, which takes 5 s.
camoucat.host_gpu = lambda *_: ("Mesa/X.org", "llvmpipe, or similar")

# Runs an agent's code and answers with text: JSON that also shows what JSON leaves out, such as an error or a Map.
RUN = """async () => {
    const kind = v => Object.prototype.toString.call(v).slice(8, -1);
    const isError = v => v instanceof Error || ["Error", "DOMException"].includes(kind(v));
    const plain = v => {
        if (typeof v === "bigint") return String(v);
        if (!v || typeof v !== "object") return v;
        if (isError(v)) return {name: v.name, message: v.message, stack: v.stack, ...(v.cause && {cause: v.cause}), ...v};
        if (["Map", "Headers", "FormData", "URLSearchParams"].includes(kind(v))) return Object.fromEntries(v);
        if (kind(v) === "Set" || ArrayBuffer.isView(v)) return Array.from(v);
        return v instanceof Element ? v.outerHTML : v;
    };
    const text = v => {
        const parents = [];  // [the value, what stands for it]
        return typeof v === "string" ? v : JSON.stringify(v, function (_, v) {
            while (parents.length && parents.at(-1)[1] !== this) parents.pop();
            if (parents.some(p => p[0] === v)) return "[circular]";
            const shown = plain(v);
            if (shown && typeof shown === "object") parents.push([v, shown]);
            return shown;
        }) ?? "null";
    };
    let got;
    try {
        got = await (async () => {%s
})();
    } catch (e) {
        throw new Error(isError(e) ? `${e.name}: ${e.message}` : text(e));
    }
    return text(got);
}"""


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


def hide(text: str, values: list[str]) -> str:
    """Hide these values wherever they are, also as a request writes them."""
    for v in sorted({v for v in values if len(v) >= 4}, key=len, reverse=True):
        for form in {v, json.dumps(v)[1:-1], json.dumps(v, ensure_ascii=False)[1:-1], quote(v, safe=""), quote_plus(v)}:
            text = text.replace(form, "••••")
    return text


# The name that all addresses of a site share, such as shop.co.il for www.shop.co.il: the shortest that may have a cookie.
SITE_NAME = """() => {
  const parts = location.hostname.split(".");
  for (let i = parts.length - 1; i > 0; i--) {
    const name = parts.slice(i).join("."), set = more => { document.cookie = `__name=1; path=/; domain=${name}${more}`; };
    set("");
    if (document.cookie.includes("__name=1")) { set("; max-age=0"); return name; }
  }
  return location.hostname;
}"""


def origin(url: str) -> str:
    u = urlsplit(url)
    return f"{u.scheme}://{u.netloc}".lower()


def short(text: str, n: int) -> str:
    text = " ".join(text.split())
    return text if len(text) <= n else text[:n] + "…"


def readable(body: bytes) -> str:
    """A body as text: unpacked when it is gzip, and with a mark for each byte that is not text, such as a file in a form."""
    try:
        body = zlib.decompressobj(wbits=31).decompress(body, 1_000_000)
    except zlib.error:
        pass
    return body.decode(errors="replace")


def unpinned(env: dict, *names: str) -> dict:
    """The identity without the values whose names begin like this."""
    parts = sorted((k for k in env if k.startswith("CAMOU_CONFIG_")), key=lambda k: int(k.rsplit("_", 1)[1]))
    config = json.loads("".join(env[k] for k in parts))
    config = {k: v for k, v in config.items() if not k.startswith(names)}
    return {**{k: v for k, v in env.items() if k not in parts}, "CAMOU_CONFIG_1": json.dumps(config)}


class Screen:
    """The display, sound and Selkies. If one of them ends, the machine ends."""

    ENV = {
        "DISPLAY": ":1",
        "PULSE_SERVER": f"unix:{WORK}/pulse",
        "XDG_RUNTIME_DIR": str(WORK / "run"),
        "HOME": str(WORK),  # the real one is read-only
        "CUPS_SERVER": str(WORK / "run/selkies-cups/cups.sock"),
    }

    zoomer = None
    ZOOM = WORK / "run/xsettingsd.conf"

    def zoom(self, percent: int):
        """Firefox follows this setting while it runs; pages then see a narrower window."""
        self.ZOOM.write_text(f"Xft/DPI {percent * 96 * 1024 // 100}\n")
        if self.zoomer:
            self.zoomer.send_signal(signal.SIGHUP)

    async def _run(self, *cmd, env=None):
        proc = await asyncio.create_subprocess_exec(*map(str, cmd), env={**os.environ, **self.ENV, **(env or {})})
        TASKS.spawn(self._watch(proc, Path(cmd[0]).name))
        return proc

    async def _watch(self, proc, name):
        code = await proc.wait()
        print(f"{name} ended ({code})")
        os._exit(1)

    async def _ready(self, path: Path):
        for _ in range(500):
            if path.exists():
                return
            await asyncio.sleep(0.01)
        raise RuntimeError(f"{path.name} did not appear")

    async def start(self):
        (WORK / "run").mkdir(mode=0o700)
        # Puts the browser's folder in the side bar of every file window.
        bookmarks = WORK / ".config/gtk-3.0/bookmarks"
        bookmarks.parent.mkdir(parents=True, exist_ok=True)
        bookmarks.write_text(f"file://{DOWNLOADS} Files\n")
        # Larger than the first size, so that the screen can follow the person's window.
        await self._run(TOOLS / "Xvfb", ":1", "-screen", "0", "2560x1600x24", "-nolisten", "tcp", "+extension", "RANDR")
        await self._ready(Path("/tmp/.X11-unix/X1"))
        self.zoom(100)
        self.zoomer = await self._run("xsettingsd", "-c", self.ZOOM)
        if "sound" in FEATURES:
            await self._run(
                TOOLS / "pulseaudio", "-n", "--daemonize=no", "--exit-idle-time=-1", "--log-level=error",
                "-p", "/opt/venv/lib/selkies/pulse/modules",
                "-L", f"module-native-protocol-unix socket={WORK}/pulse auth-anonymous=1",
                "-L", "module-null-sink sink_name=output",
            )  # fmt: skip
            await self._ready(WORK / "pulse")
        size = await asyncio.create_subprocess_exec("selkies", "resize", "%dx%d" % SIZE, env={**os.environ, **self.ENV})
        await size.wait()
        on = lambda name: str(name in FEATURES).lower()  # noqa: E731
        await self._run(
            "selkies", "--addr=0.0.0.0", "--port=8080", "--enable-https=false", "--mode=websockets", "--enable-dual-mode=false",
            "--use-cpu=true", "--encoder=h264enc", "--framerate=60",
            # Selkies takes a still page for a slow connection. Below 2000 kbps a page cannot be read while it moves.
            "--video-bitrate=8000,2000-1000000",
            # The browser always fills the screen; there are no menus or shortcuts to anything else.
            "--wm=true", "--wm-maximize=locked", "--wm-decorations=false", "--wm-menus=false", "--wm-keybinds=false",
            "--color-scheme=light",
            f"--audio-enabled={on('sound')}", f"--microphone-enabled={on('microphone')}", "--microphone-on-start=false",
            f"--webcam-enabled={on('camera')}", "--webcam-on-start=false", f"--enable-clipboard={on('clipboard')}",
            f"--file-transfers={'upload,download' if 'files' in FEATURES else 'none'}", f"--file-manager-path={DOWNLOADS}",
            f"--printing-enabled={on('printing')}", "--mac-ctrl-click-as-right-click=true", "--resize-min-short-side=720", "--gamepad-enabled=false", "--command-enabled=false", "--enable-sharing=false",
            "--ui-show-logo=false", "--ui-sidebar-show-apps=false", "--ui-sidebar-show-sharing=false",
            "--ui-sidebar-show-gamepads=false", "--ui-sidebar-show-fullscreen=false", "--ui-title=Desktop",
            env={"SELKIES_BASIC_AUTH_USER": "machine", "SELKIES_BASIC_AUTH_PASSWORD": SECRET, "SELKIES_COMPUTER_USE_TOKEN": SECRET},
        )  # fmt: skip


class Tasks:
    def __init__(self):
        self.running = set()

    def spawn(self, coro):
        task = asyncio.ensure_future(coro)
        self.running.add(task)
        task.add_done_callback(lambda t: (self.running.discard(t), t.cancelled() or t.exception()))


TASKS = Tasks()


class Browser:
    def __init__(self):
        self.launcher = None
        self.context = None
        self.page = None
        self.identity = None
        self.lock = asyncio.Lock()
        self.question = None  # the page's dialog, while it may be open
        self.asked = asyncio.Event()
        self.secrets = {}  # name: (site, value)
        self.sent = {}  # host: its newest data request, for the headers of a saved login
        self.requests, self.errors = [], []  # since the last answer that told them
        self.fields = []  # the values of secret fields at the last action: a late request can hold them
        self.seen = None  # the page as the agent knows it

    # -- life cycle ---------------------------------------------------------------------------

    def _identity(self, saved: dict | None) -> dict:
        """What sites recognise this browser by: made once per browser version, then carried in the state."""
        version = (Path.home() / ".cache/camoucat/config.json").read_text()
        fonts = WORK / "fontconfig"  # the image links the launcher's font set here
        fonts.mkdir(exist_ok=True)
        if saved and saved["version"] == version:
            for name, text in saved["fonts"].items():
                (fonts / Path(name).name).write_text(text)
            return saved
        # The host's real system and stable canvas output: random output on every read is itself a tell.
        options = camoucat.launch_options(
            headless=True, os="linux", canvas_noise=False, window=SIZE, addons=["/opt/recorder"], i_know_what_im_doing=True
        )
        # Some identities draw everything larger; the person's view decides that (Screen.zoom).
        options["firefox_user_prefs"].pop("layout.css.devPixelsPerPx", None)
        options["env"] = unpinned(options["env"], "window.devicePixelRatio")
        return {"version": version, "options": options, "fonts": {f.name: f.read_text() for f in fonts.iterdir()}}

    async def start(self, state: dict | None = None):
        if self.context:
            return
        state = state or {}
        self.identity = await asyncio.to_thread(self._identity, state.get("identity"))
        options = {**self.identity["options"], "user_data_dir": str(WORK / "profile"), "headless": not SCREEN, "no_viewport": True}
        options["firefox_user_prefs"] = {**options["firefox_user_prefs"], "ui.systemUsesDarkTheme": 0,
            "browser.quitShortcut.disabled": True, "browser.tabs.closeWindowWithLastTab": False,
            "dom.input.fallbackUploadDir": str(DOWNLOADS),  # where the file window opens
            "layout.css.backdrop-filter.enabled": False,  # without a graphics card, a page with a blurred panel draws 15 pictures a second
            # The glide after a click of the wheel, long enough to hide the step and no longer.
            "general.smoothScroll.msdPhysics.enabled": False, "general.smoothScroll.mouseWheel.durationMinMS": 80, "general.smoothScroll.mouseWheel.durationMaxMS": 80,
            "ui.key.menuAccessKeyFocuses": False,  # a Mac's Cmd key arrives as Alt first
        }  # fmt: skip
        if SCREEN:
            options["env"] = {**unpinned(options["env"], "window.outer", "window.inner", "window.screen"), **Screen.ENV}
        self.launcher = AsyncCamoucat(from_options=options, persistent_context=True, i_know_what_im_doing=True)
        context = await self.launcher.__aenter__()
        context.set_default_timeout(INPUT_TIMEOUT_MS)
        if state.get("storage"):
            # Playwright does this in a window of its own, whose last tab becomes an empty one. The recorder
            # extension closes that window. This is before _adopt, so the empty tab is never the active one.
            await context.set_storage_state(state["storage"])
        context.on("page", self._adopt)
        context.on("request", self._requested)
        context.on("weberror", lambda e: self._failed(str(e.error)))
        context.on("console", lambda m: m.type == "error" and self._failed(m.text))
        context.on("close", lambda _: self._ended())
        self.context = context
        self._adopt(context.pages[0] if context.pages else await context.new_page())

    async def stop(self):
        if self.context:
            launcher = self.launcher
            self.context = self.page = None
            await launcher.__aexit__(None, None, None)

    def _ended(self):
        """A crash, or a person who quit it. The machine ends too, so nobody takes an empty browser for this one."""
        if self.context:
            os._exit(1)

    async def state(self, storage: bool) -> dict:
        if not self.context:
            raise Refused("the browser is not open")
        url = self.page.url if self.page else ""
        if self.page and await self._answered():
            self.fields += await self._secrets(strict=False)
        # A person hands back now: what they sent, such as a password, is not for the agent.
        self.requests, self.errors = [], []
        if not storage:
            return {"identity": self.identity, "url": url}
        if not await self._answered():
            await self.question.dismiss()  # the page cannot be read before that
            self.question = None
        return {
            "identity": self.identity,
            # An empty window covers the page while this reads what other sites stored.
            "storage": await self.context.storage_state(indexed_db=True),
            "url": url,
        }

    def _adopt(self, page):
        """The newest tab is the active one (a login pop-up must be seen); closing it goes back."""
        self.page = page
        page.on("close", self._tab_closed)
        page.on("download", lambda d: TASKS.spawn(self._download(d)))
        page.on("dialog", self._asked)

    async def back(self) -> dict:
        """The person's Back button: the page before, or out of a pop-up that has none."""
        page, url = self.page, self.page.url
        await page.go_back(wait_until="commit", timeout=LOAD_TIMEOUT_MS)
        if page.url in (url, "about:blank"):  # nothing before it, or only the empty page that a tab starts with
            if len(self.context.pages) > 1:
                await page.close()
            elif page.url != url:
                await page.go_forward(wait_until="commit", timeout=LOAD_TIMEOUT_MS)
        return {}

    def _asked(self, dialog):
        """A question of the page, such as "Are you sure?", waits for the person at the screen or for the agent."""
        if dialog.type == "beforeunload":
            TASKS.spawn(dialog.accept())
        else:
            self.question = dialog
            self.asked.set()

    def _failed(self, error: str):
        self.errors = [*self.errors[-19:], error]

    def _requested(self, request):
        if request.resource_type in DATA:
            self.requests = [*self.requests[-9:], request]
            if request.resource_type != "document":
                self.sent[urlsplit(request.url).hostname] = request

    async def _answered(self) -> bool:
        """The page stands still until its question is answered, and Playwright does not say when a person did that."""
        if self.question:
            try:
                await asyncio.wait_for(self.question.page.evaluate("0"), 1)
            except (PlaywrightError, TimeoutError):
                if not self.question.page.is_closed():
                    return False
        self.question = None
        self.asked.clear()
        return True

    async def _download(self, d):
        async with arriving(Path(d.suggested_filename).name) as part:
            await d.save_as(part)

    def _tab_closed(self, page):
        if self.context and page == self.page:
            self.page = self.context.pages[-1] if self.context.pages else None

    async def where(self) -> dict:
        page = self.page
        try:
            return {"url": page.url if page else "", "title": await page.title() if page else ""}
        except PlaywrightError:  # mid-navigation
            return {"url": page.url, "title": ""}

    # -- the agent's actions ------------------------------------------------------------------

    async def act(self, a: dict) -> dict:
        name = a.get("action")
        handler = getattr(self, f"do_{name}", None)
        if not handler:
            raise Refused(f"unknown action {name!r}")
        if name == "open":
            await self.start()
        elif not self.page:
            raise Refused("the browser is not open: call browser_open first")
        if name == "answer" or await self._answered():
            self.asked.clear()
            work, asked = asyncio.ensure_future(self._do(handler, a)), asyncio.ensure_future(self.asked.wait())
            await asyncio.wait({work, asked}, return_when=asyncio.FIRST_COMPLETED)
            asked.cancel()
            if work.done():
                return work.result()
            work.cancel()
        raise Refused(f"the page asks {self.question.message[:300]!r} and waits: answer it with browser_answer")

    async def _do(self, handler, a: dict) -> dict:
        name, page = a["action"], self.page
        if name in ("read", "screenshot", "tabs", "scroll", "login"):
            extra = await handler(a) or {}
            return {**await self.where(), **extra}
        # What is secret now can be in a request that leaves the page.
        fields = [] if name == "answer" else await self._secrets(strict=False)
        secret = list(dict.fromkeys(self.fields + fields))
        if a.get("more"):  # one of several steps: "news" tells about all of them at the end
            self.fields = secret
            await handler(a)
            if page != self.page:
                self.seen = None  # that was another tab
            return {}
        self.fields = fields or self.fields
        extra = await handler(a) or {}
        filling = name == "select" or name == "type" and not a.get("submit")
        news = await self._news(secret, 0.3 if filling else ANSWER_S)
        if name != "open" and page == self.page and (name != "type" or a.get("submit")):
            news += await self._changes()
        return {**await self.where(), **extra, "news": news}

    async def _news(self, secret: list[str], wait: float) -> list[str]:
        """What the page asked its servers for since the last answer, and what went wrong in it."""
        requests, errors, self.requests, self.errors = self.requests, self.errors, [], []
        until = asyncio.get_running_loop().time() + wait
        secret = secret + [v for _, v in self.secrets.values()]

        body = max(500, MAX_BODIES // max(1, len(requests)))  # a page that asks for much must not fill the answer

        def clean(text: str, n: int) -> str:
            return short(hide(text, secret), n)

        async def line(request) -> str:
            says = f"{request.method} {clean(request.url, 300)}"
            if request.method != "GET" and request.post_data_buffer:
                says += f"\n  sent: {clean(readable(request.post_data_buffer), body)}"
            try:
                async with asyncio.timeout_at(until):
                    response = await request.response()
                    if request.resource_type == "document" and request.method == "GET" and (not response or response.status < 400):
                        return ""  # the page itself is no news
                    if not response:
                        return f"{says}\n  failed: {request.failure}"
                    says = says.replace("\n", f" -> {response.status}\n", 1) if "\n" in says else f"{says} -> {response.status}"
                    if response.status >= 400 or request.method != "GET" and request.resource_type != "document":
                        says += f"\n  answer: {clean(readable(await response.body()), body)}"
            except TimeoutError:
                says += "\n  no answer yet"
            except PlaywrightError:  # the page moved on
                pass
            return says

        lines = [f"request: {x}" for x in await asyncio.gather(*map(line, requests)) if x]
        return lines + [f"page error: {clean(e, 300)}" for e in dict.fromkeys(errors)][:5]

    async def _changes(self) -> list[str]:
        """The page's lines that are not as the agent read them last."""
        if self.seen is None:
            return []
        before = self.seen
        try:
            after = await self._text()
            before, after = (t.replace(" [active]", "") for t in (before, after))  # where the cursor is
        except (PlaywrightError, Refused):  # still loading
            self.seen = None
            return ["The page is changing: read it again."]
        lines = [x for x in difflib.unified_diff(before.split("\n"), after.split("\n"), n=0, lineterm="") if not x.startswith(("---", "+++", "@@"))]
        if sum(map(len, lines)) > MAX_CHANGES:
            self.seen = None
            return ["Much of the page changed: read it again."]
        return ["Changed on the page (- before, + now):\n" + "\n".join(lines)] if lines else ["Nothing changed on the page yet."]

    def _ref(self, a):
        if not re.fullmatch(r"(f\d+)?e\d+", a.get("ref") or ""):
            raise Refused("ref must come from browser_read, for example e12")
        return self.page.locator(f"aria-ref={a['ref']}")

    async def _text(self, ref=None) -> str:
        secret = await self._secrets()
        text = await (self._ref({"ref": ref}) if ref else self.page).aria_snapshot(mode="ai")
        text = hide(mask(text, secret + await self._secrets()), [v for _, v in self.secrets.values()])
        if not ref:
            self.seen = text
        return text

    async def do_open(self, a):
        self.seen = None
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

    async def _secrets(self, strict=True) -> list[str]:
        out = []
        for frame in self.page.frames:
            try:
                out += await frame.locator(SECRET_FIELDS).evaluate_all("els => els.map(e => e.value)")
            except PlaywrightError:
                if strict and not frame.is_detached():
                    raise Refused("the page is still changing: read it again")
        return out

    async def do_read(self, a):
        text = await self._text(a.get("ref"))
        if len(text) > MAX_SNAPSHOT:
            text = text[:MAX_SNAPSHOT] + "\n[cut: it is longer than this. Read one part of it: give the ref of that part]"
        return {"text": text}

    async def do_click(self, a):
        await self._ref(a).click()
        await self._settle()

    async def do_type(self, a):
        field, text = self._ref(a), a.get("text") or ""
        if a.get("secret"):
            # The element itself, not its ref: between this check and the typing it cannot become another site's.
            field = await field.element_handle()
            site, text = self.secrets.get(a["secret"], ("", ""))
            if not site:
                raise Refused("no secret with that name: send it first. A new browser, also one that got a screen, does not have it")
            here = origin((await field.owner_frame()).url)
            if here != site:
                raise Refused(f"that secret is for {site}, and this field is on {here}")
            await field.fill(text)
        elif len(text) > 150:
            await field.fill(text)
        else:
            await field.fill("")
            await field.press_sequentially(text, delay=25)
        if a.get("submit"):
            await field.press("Enter")
            await self._settle()

    async def do_answer(self, a):
        if await self._answered():
            raise Refused("the page asks nothing now")
        question, self.question = self.question, None
        self.asked.clear()
        if a.get("yes"):
            await question.accept(a.get("text") or "")
        else:
            await question.dismiss()
        await self._settle()

    async def do_js(self, a):
        try:
            text = await asyncio.wait_for(self.page.evaluate(RUN % (a.get("code") or "")), SCRIPT_S)
        except TimeoutError:
            raise Refused(f"the code did not end in {SCRIPT_S} seconds")
        text = hide(text, await self._secrets(strict=False) + [v for _, v in self.secrets.values()])
        return {"text": text if len(text) <= MAX_SNAPSHOT else text[:MAX_SNAPSHOT] + "\n[cut: return less]"}

    async def do_login(self, a):
        """Saves the login of the current page's site to a file, or puts it back."""
        path, site = DOWNLOADS / f"{a.get('file') or ''}.json", origin(self.page.url)
        if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_-]{0,60}", a.get("file") or ""):
            raise Refused("file must be a short name of letters and digits, without an ending")
        if a.get("do") == "save":
            await self._save_login(path, site)
            return {"text": f"saved for {site}: {path.stem}.curl and {path.stem}.json"}
        elif a.get("do") == "load":
            await self._load_login(path, site)
            return {"text": "loaded, and the page was opened again with it"}
        else:
            raise Refused("do must be save or load")

    async def _save_login(self, path: Path, site: str):
        cookies = await self.context.cookies(self.page.url)
        name = await self.page.evaluate(SITE_NAME)  # a login and the data often come from a neighbour, such as login. or api.
        ours = lambda host: f".{(host or '').lstrip('.')}".endswith(f".{name}")
        everywhere = [c for c in await self.context.cookies() if ours(c["domain"])]
        asked = [r for h, r in self.sent.items() if ours(h)]
        headers = {k: v for r in asked for k, v in (await r.all_headers()).items() if k == "authorization" or k.startswith("x-")}
        storage, tab = await self.page.evaluate("() => [{...localStorage}, {...sessionStorage}]")
        agent = await self.page.evaluate("() => navigator.userAgent")
        login = {"site": site, "cookies": everywhere, "headers": headers, "storage": storage, "session_storage": tab, "user_agent": agent}
        path.write_text(json.dumps(login))
        send = {"User-Agent": agent, **headers, "Cookie": "; ".join(f"{c['name']}={c['value']}" for c in cookies)}
        lines = [f"header = {json.dumps(f'{k}: {v}', ensure_ascii=False)}" for k, v in send.items() if v]
        path.with_suffix(".curl").write_text(f"# only for {site}\n" + "\n".join(lines) + "\n")

    async def _load_login(self, path: Path, site: str):
        try:
            login = json.loads(path.read_text())
            theirs, cookies, headers, storage = login["site"], login["cookies"], login.get("headers") or {}, login.get("storage") or {}
        except (OSError, ValueError, KeyError, TypeError):
            raise Refused("no saved login in that file")
        if origin(theirs) != site:
            raise Refused(f"that login is for {theirs}: open that site first")
        await self.context.add_cookies(cookies)
        fill = "all => [localStorage, sessionStorage].forEach((to, i) => Object.entries(all[i]).forEach(([k, v]) => to.setItem(k, v)))"
        await self.page.evaluate(fill, [storage, login.get("session_storage") or {}])
        if headers:
            # Only to this site, and what the page sends itself comes first.
            await self.context.route(f"{site}/**", lambda route: route.continue_(headers={**headers, **route.request.headers}))
        self.seen = None
        await self.page.reload(wait_until="commit", timeout=LOAD_TIMEOUT_MS)
        await self._settle()

    async def do_news(self, a):
        """Nothing to do: the answer is what the steps before it did."""

    async def do_key(self, a):
        await self.page.keyboard.press(a.get("key") or "")
        await self._settle()

    async def do_select(self, a):
        await self._ref(a).select_option(a.get("values") or [])

    async def do_upload(self, a):
        path = DOWNLOADS / (a.get("file") or "")
        if path.parent != DOWNLOADS or not path.is_file():
            raise Refused("no file with that name in the browser's folder: put it there first")
        try:
            async with self.page.expect_file_chooser() as chooser:
                await self._ref(a).click()
            await (await chooser.value).set_files(path)
        except PlaywrightTimeout:
            raise Refused("that element does not ask for a file: give the ref of the page's upload button or file field")
        await self._settle()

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
        return {"tabs": [{"index": n, "url": p.url, "active": p == self.page} for n, p in enumerate(self.context.pages)]}

    async def do_screenshot(self, a):
        shot = await self.page.screenshot(type="jpeg", quality=70, scale="css")
        return {"image": base64.b64encode(shot).decode()}


class Records:
    """The recorder extension on one side (through forward.py), the server on the other."""

    def __init__(self):
        self.extension = None
        self.server = None
        self.window = None  # what the extension must make of the browser's windows

    async def serve(self):
        await asyncio.start_unix_server(self._extension, str(WORK / "records.sock"), limit=32 * 1024)

    async def _extension(self, reader, writer):
        self.extension = writer
        if self.window:
            self.command(self.window)
        try:
            async for line in reader:
                if self.server:
                    await self.server.send_str(line.decode())
        except (ValueError, ConnectionError) as e:
            print("records dropped:", type(e).__name__)
        finally:
            if self.extension is writer:
                self.extension = None
            writer.close()

    def command(self, text: str):
        if self.extension:
            self.extension.write(json.dumps(json.loads(text)).encode() + b"\n")


    def toolbar(self, show: bool):
        self.window = json.dumps({"cmd": "window", "state": "maximized" if show else "fullscreen"})
        self.command(self.window)


BROWSER = web.AppKey("browser", Browser)
RECORDS = web.AppKey("records", Records)
SCREEN_KEY = web.AppKey("screen", Screen)


@web.middleware
async def authorized(request: web.Request, handler):
    if not SECRET or not hmac.compare_digest(request.headers.get("Authorization", "").encode(), f"Bearer {SECRET}".encode()):
        raise web.HTTPUnauthorized()
    return await handler(request)


async def health(request: web.Request) -> web.Response:
    return web.json_response({"ok": True})


async def answer(request: web.Request, work) -> web.Response:
    async with request.app[BROWSER].lock:
        try:
            return web.json_response(await work)
        except Refused as e:
            return web.json_response({"error": str(e)})
        except PlaywrightError as e:
            # Playwright's call log repeats the arguments, so only its first line goes back.
            return web.json_response({"error": e.message.split("\n")[0][:300]})
        except Exception as e:  # the launcher's own errors: the caller gets an answer, the operator the detail
            traceback.print_exc()
            return web.json_response({"error": f"the browser failed ({type(e).__name__})"})


async def start(request: web.Request) -> web.Response:
    browser, body = request.app[BROWSER], await request.json()

    async def work():
        await browser.start(body.get("state"))
        if re.match(r"https?://", body.get("url") or ""):
            try:
                await browser.do_open({"url": body["url"]})
            except PlaywrightError:
                pass  # the site is down: the browser is open all the same
        return await browser.where()

    return await answer(request, work())


async def act(request: web.Request) -> web.Response:
    return await answer(request, request.app[BROWSER].act(await request.json()))


async def back(request: web.Request) -> web.Response:
    return await answer(request, request.app[BROWSER].back())


async def zoom(request: web.Request) -> web.Response:
    request.app[SCREEN_KEY].zoom((await request.json())["percent"])
    return web.json_response({})


async def toolbar(request: web.Request) -> web.Response:
    request.app[RECORDS].toolbar((await request.json())["show"])
    return web.json_response({})


async def state(request: web.Request) -> web.Response:
    return await answer(request, request.app[BROWSER].state("address" not in request.query))


@asynccontextmanager
async def arriving(name: str):
    """Where to write a file that is on its way: it gets its name when it is whole."""
    part = DOWNLOADS / f".{secrets.token_hex(8)}"
    try:
        yield part
        part.replace(DOWNLOADS / name)
    finally:
        part.unlink(missing_ok=True)


async def files(request: web.Request) -> web.Response:
    found = sorted((f for f in DOWNLOADS.iterdir() if f.is_file() and not f.name.startswith(".")), key=lambda f: f.stat().st_mtime)
    return web.json_response({"files": [{"name": f.name, "size": f.stat().st_size} for f in found]})


def filename(request: web.Request) -> str:
    name = request.match_info["name"]
    if name != Path(name).name or name.startswith("."):
        raise web.HTTPNotFound()
    return name


async def get_file(request: web.Request) -> web.StreamResponse:
    path = DOWNLOADS / filename(request)
    if not path.is_file():
        raise web.HTTPNotFound()
    return web.FileResponse(path)


async def put_file(request: web.Request) -> web.Response:
    try:
        async with arriving(filename(request)) as part:
            with part.open("wb") as f:
                async for piece in request.content.iter_chunked(1 << 20):
                    f.write(piece)
    except OSError as e:
        return web.json_response({"error": f"the file was not saved: {e.strerror}"})
    return web.json_response({})


async def put_secret(request: web.Request) -> web.Response:
    site, value = request.query.get("site", ""), (await request.text()).removesuffix("\n")
    if not re.match(r"https?://[^/]", site) or not value:
        return web.json_response({"error": "say which site it is for, ?site=https://example.com, and send the value"})
    request.app[BROWSER].secrets[request.match_info["name"]] = (origin(site), value)
    return web.json_response({})


async def records(request: web.Request) -> web.WebSocketResponse:
    link = request.app[RECORDS]
    ws = web.WebSocketResponse(heartbeat=20, max_msg_size=16 * 1024)
    await ws.prepare(request)
    link.server = ws
    try:
        async for msg in ws:
            if msg.type == WSMsgType.TEXT:
                link.command(msg.data)
    finally:
        if link.server is ws:
            link.server = None
            link.command('{"cmd": "record stop"}')
    return ws


async def life(app: web.Application):
    app[BROWSER], app[RECORDS] = browser, link = Browser(), Records()
    DOWNLOADS.mkdir(parents=True, exist_ok=True)
    await link.serve()
    if SCREEN:
        app[SCREEN_KEY] = Screen()
        await app[SCREEN_KEY].start()
    yield
    async with browser.lock:
        await browser.stop()


def application() -> web.Application:
    app = web.Application(middlewares=[authorized], client_max_size=64 << 20)
    app.cleanup_ctx.append(life)
    app.add_routes([
        web.get("/health", health), web.post("/start", start), web.get("/state", state),
        web.post("/act", act), web.post("/zoom", zoom), web.post("/back", back),
        web.post("/toolbar", toolbar), web.get("/records", records),
        web.get("/files", files), web.get("/files/{name}", get_file), web.put("/files/{name}", put_file),
        web.put("/secrets/{name}", put_secret),
    ])  # fmt: skip
    return app


def main():
    web.run_app(application(), port=8081, access_log=None, print=None, shutdown_timeout=2)


if __name__ == "__main__":
    main()
