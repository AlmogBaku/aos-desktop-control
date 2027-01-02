"""The skill's session.py, against a browser that keeps cookies as Chromium does."""

import importlib.util
import json
import os
import tempfile
import unittest
from pathlib import Path

spec = importlib.util.spec_from_file_location("session", Path(__file__).parents[1] / "capabilities/desktop/skills/desktop/scripts/session.py")
session = importlib.util.module_from_spec(spec)
spec.loader.exec_module(session)

SITE = "https://shop.test"


class Chromium:
    def __init__(self):
        self.cookies, self.scripts = [{"name": "old", "value": "1", "domain": "shop.test", "path": "/"}, {"name": "other", "value": "1", "domain": "myshop.test", "path": "/"}], []

    def __call__(self, method, **a):
        if method == "Runtime.evaluate":
            self.scripts.append(a["expression"])
            code = a["expression"]
            return {"result": {"value": '[{"cart": "7"}, {"step": "2"}]' if "stringify" in code else "shop.test" if code == session.SITE_NAME else SITE}}
        if method == "Storage.getCookies":
            return {"cookies": list(self.cookies)}
        if method == "Network.deleteCookies":
            self.cookies = [c for c in self.cookies if c["name"] != a["name"]]
        if method == "Network.setCookie":
            if a.get("sameSite") == "None" and not a.get("secure") or a.get("expires", 1) < 0:
                return {"success": False}
            if a["name"] == "broken":
                raise ValueError("invalid")
            self.cookies.append(a)
        return {}


def cookie(name, **more):
    return {"name": name, "value": "v", "domain": "shop.test", "path": "/", "expires": -1, "httpOnly": True, "secure": False, "sameSite": "None", **more}


class SessionTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.file = os.path.join(folder.name, "shop.json")

    def write(self, *cookies):
        Path(self.file).write_text(json.dumps({"site": SITE, "cookies": cookies, "storage": {"cart": "7"}, "session_storage": {"step": "2"}}))

    def test_loads_what_firefox_saved(self):
        self.write(cookie("session"), cookie("wide", domain=".shop.test", secure=True, expires=2e9))
        browser = Chromium()
        session.load(browser, self.file)
        self.assertEqual(browser.cookies, [
            {"name": "other", "value": "1", "domain": "myshop.test", "path": "/"},
            {"name": "session", "value": "v", "path": "/", "httpOnly": True, "secure": False, "url": SITE + "/"},
            {"name": "wide", "value": "v", "domain": ".shop.test", "path": "/", "expires": 2e9, "httpOnly": True, "secure": True, "sameSite": "None"},
        ])
        self.assertIn('"cart": "7"', browser.scripts[-2])
        self.assertIn('"step": "2"', browser.scripts[-1])
        self.assertFalse(os.path.exists(self.file))

    def test_says_which_cookies_were_refused_and_keeps_the_file(self):
        self.write(cookie("session"), cookie("broken"))
        with self.assertRaisesRegex(RuntimeError, "1 of 2 cookies: broken"):
            session.load(Chromium(), self.file)
        self.assertTrue(os.path.exists(self.file))

    def test_saves_for_this_user_only(self):
        session.save(Chromium(), self.file)
        self.assertEqual(json.loads(Path(self.file).read_text()), {"site": SITE, "cookies": Chromium().cookies[:1], "storage": {"cart": "7"}, "session_storage": {"step": "2"}})
        self.assertEqual(os.stat(self.file).st_mode & 0o777, 0o600)


if __name__ == "__main__":
    unittest.main()
