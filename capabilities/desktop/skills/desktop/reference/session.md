# Take a session out of a browser

A session is what makes a site know you: its cookies, and what it keeps in local and session storage. It can be a login,
a guest's cart or a chosen language. {{tool: desktop/browser_login}} with `do: save` writes the session of the open site to the
browser's folder, as `<file>.json` for another browser and `<file>.curl` for requests. `do: load` puts a `<file>.json` back.

Each file works like a password. Use it only for that site, make it readable only to you (`chmod 600`), keep it out of the
chat, and delete your copy after the task.

## Copy it to another browser

`scripts/session.py` in this skill's folder does the same for a local Chromium. `cdp` is your function that sends one
DevTools command:

```python
import sys; sys.path.insert(0, "<this skill's folder>/scripts"); import session
print(session.save(cdp, "/tmp/shop.json"))  # the site on the open tab
print(session.load(cdp, "/tmp/shop.json"))  # replaces what the browser had for the site, and deletes the file
```

For another local browser, set the file's `cookies`, `storage` and `session_storage` with that browser's own commands.

- **Local to here:** save, `curl -T` the file to the folder, open the site here, and load.
- **Here to local:** save, get the file from the folder, load, and open the page in the same tab.

Then read the page, before you close the browser that worked. The open page and what was typed do not come along, and some
sites accept a session only from the browser that got it, above all after a check that you are not a robot. It does not
hold → go on in the browser that works. Another copy does not help.

## Send the requests yourself

`curl -K <file>.curl <address>`, with an address on that site. "Not logged in" → load `<file>.json` in a browser here, or log in
again, and save again.

A request that sends, buys, changes or deletes needs the same approval from the person as the button for it. Reading does not.
