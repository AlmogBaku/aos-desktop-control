"""Copies a site's session (cookies, local storage and session storage) between a Chromium browser of your own and a desktop browser.

The file is the one that browser_login saves and loads: {"site", "cookies", "storage", "session_storage"}. `cdp` is a function that runs one
command of the Chrome DevTools Protocol on the open tab: cdp("Network.getCookies") or cdp("Page.navigate", url=...).
"""

import json
import os
import time

# The name that all addresses of a site share, such as shop.co.il for www.shop.co.il: the shortest that may have a cookie.
SITE_NAME = """(() => {
  const parts = location.hostname.split(".");
  for (let i = parts.length - 1; i > 0; i--) {
    const name = parts.slice(i).join("."), set = more => { document.cookie = `__name=1; path=/; domain=${name}${more}`; };
    set("");
    if (document.cookie.includes("__name=1")) { set("; max-age=0"); return name; }
  }
  return location.hostname;
})()"""
FIELDS = ("name", "value", "domain", "path", "expires", "httpOnly", "secure", "sameSite")


def _js(cdp, code):
    return cdp("Runtime.evaluate", expression=code, returnByValue=True)["result"].get("value")


def _cookies(cdp):
    name = _js(cdp, SITE_NAME)
    return [c for c in cdp("Storage.getCookies")["cookies"] if f".{c['domain'].lstrip('.')}".endswith(f".{name}")]


def save(cdp, path):
    """Writes the session of the site on the open tab to a file."""
    cookies = [{k: c[k] for k in FIELDS if k in c} for c in _cookies(cdp)]
    storage, tab = json.loads(_js(cdp, "JSON.stringify([{...localStorage}, {...sessionStorage}])"))
    session = {"site": _js(cdp, "location.origin"), "cookies": cookies, "storage": storage, "session_storage": tab}
    with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as f:
        json.dump(session, f)
    return f"saved {len(cookies)} cookies of {session['site']}"


def load(cdp, path, wait=15):
    """Puts the session of a file in the browser, in place of what it had for that site, and deletes the file."""
    with open(path) as f:
        session = json.load(f)
    site = session["site"]
    cdp("Page.navigate", url=site + "/robots.txt")  # on the site, but none of its own code runs
    end = time.time() + wait
    while _js(cdp, "document.readyState === 'complete' && location.origin") != site:
        if time.time() > end:
            raise RuntimeError(f"{site} did not open")
        time.sleep(0.2)
    for c in _cookies(cdp):
        cdp("Network.deleteCookies", name=c["name"], domain=c["domain"], path=c["path"])
    refused = [c["name"] for c in session["cookies"] if not _set(cdp, site, c)]
    for to, key in (("localStorage", "storage"), ("sessionStorage", "session_storage")):
        _js(cdp, f"{to}.clear(); Object.entries({json.dumps(session.get(key) or {})}).forEach(([k, v]) => {to}.setItem(k, v))")
    if refused:
        raise RuntimeError(f"the browser refused {len(refused)} of {len(session['cookies'])} cookies: {', '.join(refused)}")
    os.remove(path)
    return f"loaded {len(session['cookies'])} cookies of {site}: open the page now, in this tab"


def _set(cdp, site, cookie):
    c = {k: cookie[k] for k in FIELDS if k in cookie}
    if c.get("expires", -1) < 0:  # until the browser closes
        c.pop("expires", None)
    if c.get("sameSite") == "None" and not c.get("secure"):  # Firefox says None when the site said nothing; Chromium refuses it
        del c["sameSite"]
    if not c["domain"].startswith("."):  # with a domain, Chromium would make a second cookie, for the subdomains too
        c["url"] = f"{site.split(':')[0]}://{c.pop('domain')}{c.get('path', '/')}"
    try:
        return cdp("Network.setCookie", **c).get("success", True)
    except Exception:  # each client has its own error for a cookie that is not valid
        return False
