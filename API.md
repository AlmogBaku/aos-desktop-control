# aos-desktop-control: the contract

The tools, the rules the server keeps, and the format of a recording. `tools/list` has each tool's exact arguments.

`<name>` is a browser's name (`m-` and 8 hex digits). `<ref>` is a guest's reference (`s-[a-z2-7]{8}`). `<handle>` is 32 hex digits. `<session>` is a recording (`session-YYYYMMDD-HHMMSS`). `t` is milliseconds since the recording began.

## 1. Addresses and callers

The server listens on this host only (`127.0.0.1`).

| Port | Serves | Reached by |
|---|---|---|
| `AOS_DESKTOP_PORT` | the live view and the link (`/<32 hex digits>/…`), and `GET /healthz` | the person's browser, through a TLS proxy that passes only the live view |
| `AOS_DESKTOP_MCP_PORT` | `/mcp` (streamable HTTP, stateless), and each browser's folder (`/files/<32 hex digits>/`, §2) | agents and the chat, on this host |

Each caller sends its own key as `Authorization: Bearer …`. The server knows only the SHA-256 of a key. Without a valid key, or on any other path, the MCP port answers 404.

| Setting | Caller | May call |
|---|---|---|
| `AOS_DESKTOP_MCP_AGENTS` | an agent | the agent tools (§2), on its own browsers |
| `AOS_DESKTOP_MCP_CLIENTS` | an interviewer | `open_desktop` (§2) |
| `AOS_DESKTOP_MCP_HOSTS` | the chat | the tools of the person's view (§3), for any handle; the chat decides who may see a view |

Most MCP clients have one connection, and so one key, for the agent and the view. Put the same `name:sha256` in `AOS_DESKTOP_MCP_AGENTS` and `AOS_DESKTOP_MCP_HOSTS`. The client then keeps the tools of the person's view away from the agent, as the MCP Apps standard requires (`visibility: ["app"]`).

When the chat has a key of its own, never give it to the agent: with it, the agent could take control back from the person.

## 2. Tools for agents

| Tool | What it does |
|---|---|
| `browser_open` | opens a browser without a screen, or a page in one that is open; answers with its `name` |
| `browser_read` | the page as text, or with `ref` one part of it; what can be used has a `ref`; secret fields read `••••` |
| `browser_click` `browser_type` `browser_key` `browser_select` `browser_scroll` `browser_tabs` `browser_screenshot` | use the page |
| `browser_steps` | up to 40 clicks, texts, choices and uploads in one call; stops at the first that fails and answers once |
| `browser_answer` | answers a question of the page, such as "Are you sure?" |
| `browser_js` | runs the agent's own JavaScript in the page; the page's own variables are in `window.wrappedJSObject` |
| `browser_login` | saves the current site's login (cookies of all its addresses, headers, local and session storage) to the browser's folder, for `curl -K` or another browser, or loads it |
| `browser_upload` | gives the page a file from the browser's folder |
| `browser_show` | gives the browser a screen and shows it in the chat; the answer also has a `link` to it (§3) |
| `ask_human` | the same, and tells the person what they must do |
| `browser_close` | closes a browser now; its name opens it again |
| `go_headless` | closes the screen and goes on without one |
| `desktop_look` `desktop_act` | a picture of the whole screen, and the mouse and keyboard on it |
| `desktop_list` | the caller's browsers |
| `recording_read` | what a person recorded in the caller's browsers: the list, one recording, or one picture |
| `open_desktop` | for interviewers: a desktop for the guest with this `ref`; the same `ref` gives the same desktop |

`browser_show` and `ask_human` take `teach`: the person wants to show how something is done. Then their view offers to record, and the browser has its tabs and address bar. Without it they see only the page; the bar comes when the mouse touches the top.

**Browsers and names.** Each browser is one container. It starts on the first call and is deleted when nobody has used it for `AOS_DESKTOP_IDLE_TIMEOUT`; a call, or a person who watches, is use. After `ask_human`, and while a person has control, it waits 4 hours instead, until Hand back. Its name works for `AOS_DESKTOP_RESUME_TTL` after the last use: a new container opens at the last address, and the answer says that typed text is lost. A name works only for the agent that opened it. One agent has at most 4 open, and everybody together `AOS_DESKTOP_MAX_MACHINES`; above that, opening is refused. A person who opens the view is held back only by the second.

**Screens.** A browser without a screen moves to a new container to get one, and back. Its page is loaded again there, with the same logins and the same browser identity. Typed text is lost.

**Answers.** An action answers with what changed on the page, the requests for data it made (address, what was sent, status, and the answer of one that failed or sent something) and the errors of the page. Values of secret fields read `••••` there too.

**Files.** Each browser has one folder: downloads land in it, and every file window opens in it. `browser_open` answers with its address, for the agent's own HTTP client:

| Request | What it does |
|---|---|
| `GET <address>` | one line per file: its size, a tab, its name; the newest last |
| `GET <address><name>` | the file |
| `PUT <address><name>` | saves a file of at most 100 MB; one with the same name is replaced |
| `PUT <address with /secrets/ in place of /files/><name>?site=https://…` | a value that `browser_type` types by its name, on that site only; in memory, until the browser closes or moves to another container |

The 128 random bits in the address are its only key, so it is as secret as a password. While a person has control, or the browser is closed, the answer is 409 with a sentence that says so. The folder moves with the browser to a screen and back, and is deleted when the browser closes. A guest's desktop has no address.

**Logins.** `logins` names a saved set of cookies and site storage, when the browser is first opened. Browsers of one agent with the same `logins` share it; the last save wins. It is saved after Hand back and when the browser closes. Without a name, nothing is saved.

What an agent may do on a site is not decided here.

## 3. Tools of the person's view

The page `ui://desktop/console` (MCP Apps) calls them with the `handle` that the opening tool answered.

| Tool | What it does |
|---|---|
| `status` | the state (`closed`, `starting`, `headless`, `screen`), who has control, what the agent asked, the recording, the number of the newest message that shows it (`shown`), and the newest live view (`view`) |
| `view_open` | opens the browser on a screen when it is not, and answers with the address of the live view |
| `control` | `take`, `hand_back`, or `back`: the page before, or out of a pop-up that has none |
| `record_start` `record_stop` | the recording |
| `speech` | one piece of audio while recording: base64, webm, mp4 or ogg |

While the live view is open, its address sends the same status by itself on every change (`desktop-status`, server-sent events), so the page asks only when it shows no picture.

**The link.** `browser_show` and `ask_human` also answer with a link, for a chat without MCP Apps, such as WhatsApp or Telegram. It opens the same page with the same tools, for that browser only.
- The agent writes the link in the chat. After Hand back the person writes "done" there: the page cannot write in the chat.
- It works only in the browser where a person first presses Continue, which keeps a cookie. Opening the address, as a chat does for a preview, does not use it up.
- It ends when the same browser is shown again (the answer has a new link), 24 hours after its last use, and when the server restarts.
- Whoever presses Continue first has the link, and the agent sees it too. When somebody else was first, the person's page says that it is in use in another browser.

**Control.** The agent or the person has it, never both.
- Every open view of a browser is "the person".
- `take` waits until the agent's running action ends. Its result is dropped.
- While the person has control, each agent action, reading included, is refused with one sentence that tells the agent to end its turn.
- Losing the connection does not give control back.
- A guest's desktop has no agent: the guest always has control.

## 4. The live view

`view_open` makes an address of 128 random bits. It is the only key. It ends 60 seconds after its last use, and with the browser. Behind it is Selkies' own page. The server passes on:

- its files (GET), the live connection (only from its own page), file uploads (only with control), downloads and prints;
- from the person's side of the live connection: picture and sound control always, and keyboard, mouse, clipboard, files, microphone, camera and screen size only with control. A message type that is on no list is dropped (`server/internal/view/filter.go`).

When the view is narrower than 480 CSS pixels, the server zooms the browser so that pages are about 500 wide and show their mobile layout. The browser still says that it is a desktop browser: a changed identity in the middle of a login looks like an attack.

Running commands, Selkies' app catalogue, its session controls and its automation address answer 404.

The server adds `page.js` to Selkies' page. The chat's sandbox may not read the clipboard or save files: the script takes pasted text from the browser's paste event, and asks the chat to open a file's address. The print dialog does not open in that sandbox; print to a PDF and download it.

## 5. A recording

`<recordings>/<name or ref>/<session>/` holds JSON lines, one file per layer, each line with `v` (1).

**`events.jsonl`** (what the person did, from the live view): `{v, t, type:"click"|"key"|"typed"|"clipboard"|"upload"|"download"|"screenshot", x?, y?, button?, key?, len?, ended_by?, frame?}` — `typed` and `clipboard` carry a length only (no text, no hash), files their size; `frame` is the picture taken then. **`key` ∈ {Enter, Tab, Escape, F1–F12, Shift, Control, Alt, Meta, Backspace, Delete, ArrowUp, ArrowDown, ArrowLeft, ArrowRight, Home, End, PageUp, PageDown}** — printable keysyms only ever aggregate into `typed.len`, never appear as `key` (Go test).

**`dom.jsonl`** (from the extension, through the browser helper): `{v, t, t_browser, tab, frame_id, action:"click"|"type"|"select"|"toggle"|"submit"|"key", page:{top, url, title}, el:{role, name, tag, id, attr_name, type, hooks:{}, label, placeholder?, text?, href, box:[x,y,w,h], sensitive, option_index?, option_count?}, x?, y?, sx?, sy?, button?, dpr?, value_len?, kind?, option_index?, option_count?, checked?, key?, ctrl?, alt?, shift?, meta?}`. Strings ≤ 80 printable chars. **`text` is a label, never a value**: present only when the element is not editable (`input`, `textarea`, `select`, `contenteditable` excluded) AND its role ∈ {button, link, tab, checkbox, radio, switch, heading, columnheader}, AND the action is not `type` (a type record is value-bearing by construction) — a button's text labels it whether it is clicked or reached by keyboard (`rowheader` is excluded: a row's header is its key, i.e. a value). **`name` is computed by the extension itself, never by a library**: `aria-label` → `aria-labelledby` referents' text → associated `<label>` text → `title` → `placeholder` (editable elements only) → text content only under the `text` rule; every text read skips value-bearing elements — by tag (`input`, `textarea`, `select`, `output`, `meter`, `progress`, `script`, `style`), by `contenteditable`, **and by role** (`textbox`, `searchbox`, `combobox`, `listbox`, `option`, `spinbutton`, `slider`, `meter`, `progressbar`, `menuitem`, `menuitemradio`, `menuitemcheckbox`) or `aria-haspopup="listbox"` — as the root or as a descendant; an `aria-labelledby` referent that is the element itself or contains it is ignored (APG self-labelled combobox), so a wrapping label's embedded control values and a widget's displayed selection never enter a name. **Choice roles** (`option`, `menuitem`, `menuitemradio`, `menuitemcheckbox`) and native `select` records never carry the choice label: `option_index` + `option_count` from the nearest `select`/`listbox`/`menu` instead. `page.title` only for the top frame. `sensitive:true` ⇒ `value_len`, `text`, `placeholder` are **omitted** (not empty). `id` and `hooks` values pass through the §7 token rule. `hooks` keys ∈ {data-testid, data-test, data-test-id, data-cy, data-qa, data-automation-id}. `key` ∈ {Enter, Tab, Escape}.

**`net.jsonl`**: `{v, t, t_browser, tab, frame, req, method, type:"main_frame"|"sub_frame"|"xmlhttprequest"|"websocket", url, initiator, t_start, t_end?, status?, req_headers:[names], resp_headers:[names], resp_type, req_body?:{kind:"json",shape}|{kind:"form",fields}|{kind:"raw",size}, resp_body?:{kind:"json",shape}|{kind:"json",shape:"unparsable",size}|{kind:"text",size}|{kind:"skipped"|"truncated"|"undecodable",size?}, redirects?:[{status,to}], error?}`. URLs are the §7 URL type. Header values never. Body structure per §7.

**`nav.jsonl`**: `{v, t, tab, frame, kind:"committed"|"history", url, transition}`.

**`transcript.jsonl`**: `{v, t, text}`, one line per piece of speech. The audio is sent to `AOS_DESKTOP_VOICE_URL`.

**`meta.json`**: `{schema_version:1, session, ref, agentId, started_at, ended_at, clock_offset_ms, layers, caps_hit}`; `open: true` until it is finished. `ref` is the browser's name, or the guest's reference.

**`frames/`** has the screenshots and **`audio/`** the speech. Both are deleted `AOS_DESKTOP_RETENTION` after the end. The rest stays.

When a machine image has no recorder extension, a recording has coordinates and screenshots only.

## 6. The written steps

`steps.jsonl` and `timeline.md` are made when the recording stops.

Clock: the server computes `t = t_browser + clock_offset_ms − t0` for every browser-layer record at export (`net` `t_start`/`t_end` likewise; an undecodable line in any layer fails the export — the server is the sole writer, so it is a bug, never data to skip), where `clock_offset_ms` is measured once at `record start` (the server's clock against the browser's) and written to `meta.json`.

A **step** = one input action (the spine; every `events.jsonl` click/key/typed record yields a step) + `dom`: the `dom.jsonl` record within ±150 ms whose tab is the focused window (typing → the `type` record for the focused element within [previous step, t + 600 ms]: the server ends a burst when the next non-printable key arrives while the extension emits `type` after its 400 ms debounce, so the pair lands after the step), else `null` with `reason ∈ {outside-browser, browser-chrome, no-listener, untrusted, late}` + `net`: records whose `initiator` frame matches and whose `t_start` ∈ [this step, next step), else the preceding step by time window; a record starting after the last step attaches to it when `t_start − t_last ≤ 5 s` (the request the last action fired), else collected under a final `unattributed` step + `frames`: nearest keyframe before/after. `narration`: what the person said between this step and the next, from `transcript.jsonl`.

`steps.jsonl`: `{v, i, t, action, dom, net:[...], frames:{before,after}, narration:[...]}`.

`timeline.md`: `# Recording <session>` header with `meta` summary; one line per step: `[mm:ss] click button "Save order" — /orders/new → POST /api/orders 201 json`; degraded: `[mm:ss] click at (x,y) — <page URL or "desktop">`; typing: `[mm:ss] type 12 chars into textbox "Customer name" (text field) — /orders/new`; a secret field (§7): `[mm:ss] type into textbox "Password" (password field, secret, value not recorded)`, and its typing burst keeps no `len` in `steps.jsonl` or `events.jsonl` (the export removes it at stop); every page-derived string inside a **computed fence** (```` max(3, longest backtick run + 1) ````) or an escaped inline code span; footer `## Unattributed requests`.

An interviewer has no tool to read a recording: a program on the same machine reads its files. Leave `frames/` and `audio/` alone, because the server deletes them later.

## 7. What is never recorded

`vectors/redact.json` has examples of these rules. The extension and the server are tested with the same file. The extension applies the rules in the page; the server refuses a record that breaks them.

- **Sensitivity predicate** (fields and keys, dropped in every mode): `type=password`; `autocomplete ∈ {current-password, new-password, one-time-code}` or `cc-*`; or the **normalised** name/id/placeholder/aria-label/title/**associated label**/**`aria-labelledby` referent text**/key matches (computed once per element from the uncapped inputs) — normalise = split camelCase, lowercase, collapse `[\s_-]+` to one space, then test `/(passw|passphrase|passcode|\bpass\b|\bpwd\b|\bpin\b|secret|token|bearer|\bauth\b|authorization|csrf|session ?id|signature|\botp\b|\bone ?time\b|\b2fa\b|\bmfa\b|verification ?code|\bssn\b|social ?security|credit ?card|card ?number|\bcvv\b|\bcvc\b|\biban\b|routing|account ?number|api ?key|private ?key)/` on the spaced form only (short tokens are word-anchored so `business_name`, `spot_price`, `phone_time` are not sensitive). Vectors are authored from this rule, not generated from an implementation.
- **Values**: never. `dom` `type` records carry `value_len` (absent for sensitive fields); `typed`/`clipboard` carry `len` only.
- **URL type**: `scheme://host/path?k1=…&k2=…`; userinfo dropped; path segments that are all digits, UUIDs, ≥ 16 chars of `[A-Za-z0-9_-]` containing ≥ 3 digits, ≥ 16 hex chars, ≥ 24 opaque chars, or containing `%` or `@` → `{id}`; inside any remaining token a digit run of ≥ 4 → `{n}` (`user-12345` → `user-{n}`); a `;param=` suffix → `;{id}` with the prefix reduced (this **token rule** also applies to element `id` and test-hook values in `dom` records); query parameter *names* only, each passed through the same token rule (a bare-token query becomes `{id}=…`); fragment dropped; `about:`/`blob:`/`data:`/`moz-extension:` → scheme only; applied to request URL, initiator, redirect targets, `Location`, `href`, page URL.
- **Body reducer** (content-type allowlist `application/json`, `*+json`, `application/x-www-form-urlencoded`, `multipart/form-data`, `text/plain`): JSON → key skeleton (key grammar `^[A-Za-z_$][A-Za-z0-9_$-]{0,63}$` else `<dynamic-key>`; values nested deeper than 8 object levels collapse to `…`; arrays → union of the first 8 elements; ≤ 64 keys per object; sensitive keys dropped); form → field names (+ filename/size for file parts); other → `{kind, size}`. Request bodies are decoded only if they parse as JSON (else `{kind:"raw", size}`), and only ≤ 256 KiB. **Response filter rules** (`webRequestBlocking` exists solely for `filterResponseData`): attach at `onHeadersReceived` only, only for allowlisted content types, only when `Content-Length` is absent or ≤ 256 KiB; every chunk is written to the page **before** it is buffered; at 256 KiB the filter `disconnect()`s (the rest streams to the page untouched) and the record says `truncated`; ≤ 16 concurrent filters / 4 MiB in flight, beyond which `skipped`; `onerror` → `disconnect()`; websocket responses are never filtered; **no listener ever returns a `BlockingResponse` other than `{}`** — no cancel, no redirect, no header change (tests: headers and body byte-identical through the filter; the only blocking listener is `onHeadersReceived`).
- **Headers**: names only, lowercased, ≤ 64.
- **Page strings**: ≤ 80 code points (no split surrogates); C0, C1, DEL, NBSP and every `\p{Cf}` (zero-width, bidi overrides, BOM) → space, whitespace collapsed; rendered only inside computed fences / code spans.
- **Events**: `isTrusted === true` only.

## 8. Settings

Environment variables, all with the prefix `AOS_DESKTOP_`. A wrong value stops the start, with its name in the message.

| Name | Default | Meaning |
|---|---|---|
| `PUBLIC_URL` | required | where a person's browser reaches the live view, without a path |
| `MCP_AGENTS` `MCP_CLIENTS` `MCP_HOSTS` | empty | `name:sha256,…` (§1); at least one agent or interviewer |
| `PORT` `MCP_PORT` | `18090` `18091` | §1 |
| `MAX_MACHINES` | `10` | open browsers at the same time, of everybody |
| `IDLE_TIMEOUT` | `15m` | until an unused browser is deleted |
| `RESUME_TTL` | `168h` | how long a name works |
| `MACHINE_IMAGE` | `aos-desktop-control-machine:latest` | |
| `MACHINE_MEMORY` `MACHINE_CPUS` | `3g` `2` | the most that one container may use |
| `FEATURES` | `sound,clipboard,files,printing,microphone,camera` | what the live view offers |
| `RETENTION` | `336h` | of pictures and audio |
| `VOICE_KEY_FILE` | empty: no voice | the file with the key of the speech service |
| `VOICE_URL` `VOICE_MODEL` | OpenAI, `gpt-4o-mini-transcribe` | any service with the same API |
| `RECORDINGS_DIR` `STATE_DIR` | under `/var/lib/aos-desktop-control` | recordings; names and saved logins |
| `CONSOLE_DIR` | in the image | the built console |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error` |

## 9. The network

The server keeps two chains of firewall rules for the containers' network. A container reaches the internet. It does not reach another container, this host, link-local and private networks, or a tailnet. Replies to the server's own connections pass. Each container has a random secret, and its control ports answer only to that.
