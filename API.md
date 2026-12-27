# aos-desktop — API contract (v0.3, MCP Apps)

This file is the only frozen format set. Writers code against it: `recorder/` (Go), `workspace/` (supervisor, extension, shim), `console/` (the MCP App), and `desktop-observe`'s `vncctl`. aos-ui is a generic MCP Apps host and holds no desktop-specific code or config.

Notation: `<ref>` matches `s-[a-z2-7]{8}`; `<session>` matches `session-\d{8}-\d{6}`; `<handle>` is 128-bit random hex (`[0-9a-f]{32}`); `<nonce>` is 128-bit random base32 (`[a-z2-7]{26}`); `t` is milliseconds since recording start (int).

## 1. Listeners

The recorder runs on the host network and binds two loopback listeners; the process refuses to start on any other address.

| Listener | Bind | Reached by | Serves |
|---|---|---|---|
| public | `127.0.0.1:<AOS_DESKTOP_PORT>` | the `desktop.<guest-host>` ingress | `GET /desktop/healthz`, `GET /desktop/ws?ticket=` — nothing else (404) |
| MCP | `127.0.0.1:<AOS_DESKTOP_MCP_PORT>` | interviewer Hermes profiles; the MCP Apps host (aos-ui) | `/mcp` (streamable HTTP, stateless, JSON responses) — never exposed through the ingress |

| Route | Auth | Purpose | Limits |
|---|---|---|---|
| `GET /desktop/healthz` | none | `{ok, version, pool:{free,leased,broken}, connections}` | — |
| `GET /desktop/ws?ticket=<ticket>` | the ticket (§3) — the **only** credential; `Origin` is not checked (the MCP App sandbox has an opaque origin, `Origin: null`) | WebSocket, subprotocol `binary`, RFB bytes ↔ `lease.rfb_sock`; the tap reads this stream | unknown/used/expired ticket or a ticket for a connection that no longer exists → 401; closed lease → 409; one WS per connection: a second upgrade replaces the first (close code 4001) |

Public response headers: `Content-Security-Policy: default-src 'none'; frame-ancestors 'none'`, `Referrer-Policy: no-referrer`, `X-Content-Type-Options: nosniff`, `Cache-Control: no-store`. No CORS headers.

MCP listener: `Cache-Control: no-store`, `nosniff`; request bodies ≤ 256 KiB; the SDK's localhost DNS-rebinding protection stays on. **Any request without a valid caller token, and any path other than `/mcp`, gets the same `404`** (no body difference, so the port does not reveal an MCP server to a caller without a token).

## 2. Callers and tokens

Each caller holds one static bearer token (32 random bytes, base64url), sent as `Authorization: Bearer <token>`. The recorder stores only `name:sha256hex(token)` lines and compares every entry in constant time. Names match `[a-z0-9-]{1,64}` and are unique across the lists.

| List | Role | May call |
|---|---|---|
| `AOS_DESKTOP_MCP_CLIENTS` | interviewer; name = the interviewer profile's `agentId` | `open_desktop` only; the app-only tools are the guest's controls and refuse it, even for its own handle |
| `AOS_DESKTOP_MCP_AGENTS` | agent with its own browser (§10) | the browser tools, on its own browser only |
| `AOS_DESKTOP_MCP_HOSTS` | MCP Apps host (aos-ui's fallback client) | the app-only tools for any live handle (the host scopes each call to the Session whose tool result carried the handle); never `open_desktop` |

`vncctl token <agentId> [--rotate]` prints a new token once (for the profile's secret store) and its hash line (for the operator). Tokens travel over loopback only and are never logged; neither are handles or tickets.

## 3. Tools and resource

All tools set `_meta.ui.resourceUri = "ui://desktop/console"`. A handler failure is a tool result with `isError: true` and a one-line text reason; the four handle refusals (malformed, unknown, closed, owned by another interviewer) share one text, so a caller cannot probe handles.

| Tool | `_meta.ui.visibility` | Input | Result (`structuredContent`) | Rules |
|---|---|---|---|---|
| `open_desktop` | `["model"]` | `{ref}` | `{handle}`; text `desktop opened for <ref>` | interviewer callers only; leases or re-attaches the workspace for `(agentId, ref)` — the same `(agentId, ref)` always returns the same handle while the lease lives; pool full → frees the least recently seen lease of the **same** `agentId` that is not recording, else tool error `no desktop free` |
| `ws_ticket` | `["app"]` | `{handle}` | `{ticket, url, expires_in:60}`; `url` = the ws form of `AOS_DESKTOP_PUBLIC_ORIGIN` + `/desktop/ws` | ticket = 32 random bytes base64url, single-use, ≤ 60 s, bound to the connection id, ≤ 3 outstanding per connection |
| `record_start` | `["app"]` | `{handle}` | `{session}` | one open recording per connection; `< 256 MiB` free on the recordings volume → tool error `disk quota`; sends `record start <nonce> <t0>` to the workspace |
| `record_stop` | `["app"]` | `{handle}` | `{session}` | stops, exports (§6); sends `record stop` |
| `status` | `["app"]` | `{handle}` | `{ref, open, session?, t?}` | `t` = ms since the recording started; the console polls ≤ 1/s |

**Lease lifetime**: from the first `open_desktop` of `(agentId, ref)` until idle (no WS and no open recording for `AOS_DESKTOP_IDLE_MINUTES`) or until the same interviewer moves to another ref with the pool full. A lease is never freed while recording. Closing a lease auto-stops an open recording first.

**Resource** `ui://desktop/console`, MIME `text/html;profile=mcp-app`, one single-file HTML document ≤ 2 MiB (the host cap), `_meta.ui.csp.connectDomains = [<ws origin>]` and no other domain. The ws origin is derived from `AOS_DESKTOP_PUBLIC_ORIGIN`: `https://h` → `wss://h`; `http://` is accepted only for `127.0.0.1`, `[::1]`, `localhost` and `*.localhost` (local testing); anything else refuses to start. The console reads `handle` from the `open_desktop` result, calls `ws_ticket`, opens the websocket, shows the capture notice (§8) before Record, and on Stop sends `ui/message` `recording saved: <session>` into the chat. Narration happens in the chat (typed or through the host's composer mic); the recorder has no narration input.

## 4. Workspace: driver, sockets, grammar, state

Per-workspace volume (gid `aos-desktop`, mode 0770) holds `rfb.sock` (Xvnc `-rfbunixpath`, `-rfbport -1`) and `workspace.sock` (supervisor listens; recorder dials; `SO_PEERCRED` uid must be the recorder uid). Inside the workspace only: `/run/aos/shim.sock` (supervisor listens; shim dials; peer uid must be the browser uid). **`rfb.sock`**: Xvnc runs as the `xvnc` uid (10003); socket mode 0660 `xvnc:aos-desktop` (was `supervisor:aos-desktop`; the browser uid is not in that group, so `SecurityTypes None` is acceptable only under this rule (gate: connecting as the browser uid fails).

**`shim.sock` grammar** (newline-delimited JSON, ≤ 16 KiB per line, else the line is dropped and counted): supervisor → shim: `{"cmd":"record start","nonce":"<nonce>","t0":<unix_ms>}` · `{"cmd":"record stop"}`; shim → supervisor: `ctl` records `{"v":1,"layer":"ctl","hello":true,"t_browser":<ms>}` · `{"v":1,"layer":"ctl","ack":"start"|"stop","nonce":"<nonce>","t_browser":<ms>}` and the `dom`/`net`/`nav` records of §5, each carrying `nonce`. The supervisor **validates every record against the §5 schema and the §7 reduced shapes** (known fields only, enum values, page strings ≤ 80 code points, **URL-typed fields ≤ 2 KiB with host ≤ 253 and in the reduced form — query values `…`, no fragment/userinfo/`%`/`@`, no opaque or long-digit segments**, `text` only on non-editable label roles and never on `type`/`key`, `id`/hook values in token form, `hooks` keys in the allowlist, numbers finite, no control/format characters) and **drops** any record that fails, whose `nonce` ≠ the active capture nonce, or that arrives while idle; it **strips** `nonce` before forwarding (§9 test: a 15 KiB `text` field is dropped). Caps (→ `meta.caps_hit`): ≤ 50 records/s, ≤ 20 000 records and ≤ 64 MiB per recording, ≤ 16 KiB per line on both sockets; the disk-quota check before `record start` requires ≥ 256 MiB free under the recordings dir.

`workspace.sock` is newline-delimited JSON, one message per line, recorder → supervisor commands and supervisor → recorder replies/records:

| Recorder → supervisor | Supervisor → recorder |
|---|---|
| `{"cmd":"lease","nonce":"<lease-nonce>"}` (the workspace never learns `ref`) | `{"ok":true,"state":"leased"}` or `{"ok":false,"state":"<state>"}` |
| `{"cmd":"reset"}` | `{"ok":true,"state":"free","report":{browser_procs:0, profile_wiped:true, home_wiped:true, tmp_wiped:true, shm_wiped:true, run_aos_wiped:true, clipboard_cleared:true, openbox_restarted:true, egress_denied:true, capture_idle:true, foreign_files:0}` (eleven fields; the recorder requires every boolean true and both counters zero, exact field count)}` or `{"ok":false,"state":"broken","report":{...}}` — **predicate for `free`**: every boolean field `true` AND `browser_procs == 0` AND `foreign_files == 0` (`find / -xdev -user browser`); any missing or unknown field → `broken` |
| `{"cmd":"status"}` | `{"state":"free|leased|resetting|broken","capture":"idle|recording","lease":"<nonce>?"}` |
| `{"cmd":"record","action":"start","nonce":"<nonce>","t0":<unix_ms>}` | `{"ok":true}` (only when `leased` and capture idle) |
| `{"cmd":"record","action":"stop"}` | `{"ok":true,"offset_ms":<int>,"caps_hit":[…],"dropped":<int>}` |
| — | records: `{"layer":"dom"|"net"|"nav"|"ctl", ...}` (§5), only while capture is `recording` |

The workspace never learns `ref` or session. State machine (recorder-side authoritative, supervisor mirrors): `free → leased` on `lease`; `leased → resetting` on `reset`; `resetting → free` only when the report is all-true; any failure/timeout (30 s) → `broken` (removed from the pool, counted in healthz, needs container restart). **Reset restarts openbox from scratch (every browser-uid process is killed first, the window manager included) and counts only live processes (a zombie awaiting reap is not one); the workspace container runs under an init so orphans are reaped. Known v0.3 limit: Xvnc itself persists across leases, so X-server state (root-window properties, X resources) is outside the reset predicate; the browser profile, HOME, tmpfs, clipboard and window manager are not. **Recorder boot**: every configured workspace is `reset` before it is offered (a lease held by a dead recorder process would otherwise leave its browser running inside a workspace the new process calls free); a workspace unreachable for 30 s or with an unclean report starts `broken`. `record start` on any state but `leased`+idle → `ok:false`. `record stop` and `reset` both force capture idle (extension listeners removed, buffers dropped).

Process model in the workspace container: the **supervisor runs as uid 0** under a six-capability bounding set (`CHOWN, DAC_OVERRIDE, FOWNER, KILL, SETGID, SETUID`; it refuses to start if `CapBnd` is wider) with `no-new-privileges` — it must kill browser-uid processes and wipe browser-owned tmpfs state; it owns `workspace.sock` (root-owned, group 10010, 0660) and `shim.sock`; it spawns the browser with an env allowlist `DISPLAY, HOME, USER, PATH, LD_LIBRARY_PATH, MOZ_APP_NAME, CAMOU_CONFIG, XDG_RUNTIME_DIR` as browser uid 10002 via `Credential`; Xvnc runs as its own uid 10003 (`xvnc`, primary gid `aos-desktop`) — never as 10001, the uid the supervisor accepts as the recorder on `workspace.sock`, and no process inside the workspace runs as 10001; openbox runs as the browser uid, started and owned by the supervisor; browser uid 10002 (Camoufox headed, profile `/home/browser/profile` 0700 per lease under a supervisor-owned 0750 parent; sandbox on: `security.sandbox.content.level ≥ 4`, `MOZ_DISABLE_CONTENT_SANDBOX` forbidden); `read_only: true` rootfs, tmpfs `/home/browser`, `/tmp`, `/dev/shm`, `/run/aos`; `cap_drop: ALL`, `cap_add` = exactly the six-capability set above, `no-new-privileges`; seccomp = Docker default + `CLONE_NEWUSER`. Forbidden browser flags/env: `--start-debugger-server`, `-juggler`, `-marionette`, `--remote-debugging-port`, `MOZ_DISABLE_CONTENT_SANDBOX`, `MOZ_DISABLE_GMP_SANDBOX`, `MOZ_SANDBOX_LOGGING`.

**Browser policy baseline** (each line is a gate): `policies.json` = Camoufox's shipped hardening + `ExtensionSettings: {"*": {installation_mode: blocked}, "recorder@aos-desktop.local": {installation_mode: force_installed, install_url: file:///opt/aos/recorder.xpi, updates_disabled: true}}`, `DisableDeveloperTools: true`, `ExtensionUpdate: false`, `DisableAppUpdate: true`; autoconfig locks `devtools.debugger.remote-enabled=false`, `devtools.debugger.prompt-connection=true`, `security.sandbox.content.level ≥ 4`, `browser.cache.disk.parent_directory=<profile>/cache`, **`xpinstall.signatures.required=false` locked by autoconfig** — the build enforces signatures even for `force_installed` policy extensions (slice 2b: `ERROR_SIGNEDSTATE_REQUIRED`) and honours the pref (spike 0a); safe because `"*": blocked` leaves ours the only admissible add-on; native-messaging manifest `allowed_extensions: [recorder@aos-desktop.local]`, manifest and shim binary root-owned 0755; no Docker socket mounted anywhere in the stack; the browser's HOME contains no `native-messaging-hosts/` (tmpfs, wiped).

**Spike 0a findings (2026-09-22, `SPIKE/SPIKE.md`) that bind the workspace build:** Camoufox sets `MOZ_APP_NAME=camoufox`, so the user-level native-messaging manifest dir is `~/.camoufox/native-messaging-hosts/` — the supervisor writes the root-owned-content manifest into the browser HOME at lease time (HOME is a tmpfs the supervisor creates and wipes; the file is owned by the supervisor uid, mode 0644) unless slice 2 proves a system-wide dir (`/usr/lib/camoufox/native-messaging-hosts/`) is honoured; the shim path in the manifest is a root-owned binary. `CAMOU_CONFIG` must be a complete fingerprint object (an empty object is rejected) — one vetted profile ships in the image; it is not a secret. The unsigned XPI installed by `ExtensionSettings` with `signedState: 0` while `xpinstall.signatures.required=false` was also set as a belt — **slice 2 must re-run without the pref** and record which route holds. Compose tmpfs modes must be written with the octal prefix (`mode=01777`). Do every `chmod` before `chown`. Content processes ran with Firefox's own seccomp filter (`Seccomp: 2`) under an unconfined Docker profile; the shipped profile must allow `CLONE_NEWUSER` and be proven with the same check.

Network: each workspace on its own compose network with a **fixed subnet** (`ws1net 172.30.1.0/24`, `ws2net 172.30.2.0/24`; the fixture service at `172.30.1.10`); the **`egress` service** (host network, `NET_ADMIN`, no Docker socket, `restart: unless-stopped`) keeps two chains of its own (checked every 5 s; rebuilt only on drift, and then in one `iptables-restore` transaction so a chain is never empty behind its jump) and a jump to each: `AOS-DESKTOP-FWD` from `DOCKER-USER` (FORWARD) — each workspace subnet → itself RETURN (the fixture; `bridge-nf-call-iptables=1` hosts filter it here too), then → `169.254.0.0/16`, `10.0.0.0/8`, `172.16.0.0/12`, `192.168.0.0/16`, `100.64.0.0/10` REJECT (`icmp-host-unreachable`, so the browser fails fast instead of hanging) — and `AOS-DESKTOP-IN` from `INPUT` — workspace subnets → host REJECT (container → bridge gateway is INPUT, which `DOCKER-USER` never sees). Subnets are validated (canonical `/24`) or the service exits and never becomes healthy. Workspaces and the recorder `depends_on` the egress service being healthy (rules applied at least once), so the boot prime never runs before the rules exist. **The supervisor verifies the fact at every reset** (`egress_denied` in the §4 report, see below): `net.ipv6.conf.all.disable_ipv6` must read `1` (compose sysctl; the filter is IPv4-only), and a TCP connect to `169.254.169.254:80` and to the workspace's default gateway `:80` must time out or be unreachable; a connection or a refusal means the host answered, so the workspace is `broken` and healthz shows it. Probe limits: on a host where `169.254.169.254` is unroutable the metadata probe times out with or without rules, so the gateway probe is the positive check; a dockerd restart flushes `DOCKER-USER` (the jump is re-inserted within 5 s) but not `INPUT`.

## 5. Layers [provisional pending spike 0a for `dom`/`net`/`nav`]

All records are JSON lines with `v` (schema version, currently 1). The recorder adds `ref` and `conn` (connection id) when writing `dom`/`net`/`nav`; writers never set them. Live `dom`/`net`/`nav` records carry `t_browser`; `t` is computed at export from `t_browser`, `meta.clock_offset_ms` and the recording start (§6) — the offset is only known after the supervisor's `ctl ack:start`.

**`events.jsonl`** (input layer, from the RFB tap): `{v, t, type:"click"|"key"|"typed"|"clipboard"|"screenshot"|"screenshot_error", x?, y?, button?, key?, len?, ended_by?, frame?, reason?, error?}` — `typed` and `clipboard` carry `len` only (no text, no hash); `frame` is a keyframe filename, kept on `typed`/`click`/`screenshot`. **`key` ∈ {Enter, Tab, Escape, F1–F12, Shift, Control, Alt, Meta, Backspace, Delete, ArrowUp, ArrowDown, ArrowLeft, ArrowRight, Home, End, PageUp, PageDown}** — printable keysyms only ever aggregate into `typed.len`, never appear as `key` (Go test).

**`dom.jsonl`** (from the extension via shim → supervisor → recorder): `{v, t, t_browser, tab, frame_id, action:"click"|"type"|"select"|"toggle"|"submit"|"key", page:{top, url, title}, el:{role, name, tag, id, attr_name, type, hooks:{}, label, placeholder?, text?, href, box:[x,y,w,h], sensitive, option_index?, option_count?}, x?, y?, sx?, sy?, button?, dpr?, value_len?, kind?, option_index?, option_count?, checked?, key?, ctrl?, alt?, shift?, meta?}`. Strings ≤ 80 printable chars. **`text` is a label, never a value**: present only when the element is not editable (`input`, `textarea`, `select`, `contenteditable` excluded) AND its role ∈ {button, link, tab, checkbox, radio, switch, heading, columnheader}, AND the action is not `type` (a type record is value-bearing by construction) — a button's text labels it whether it is clicked or reached by keyboard (`rowheader` is excluded: a row's header is its key, i.e. a value). **`name` is computed by the extension itself, never by a library**: `aria-label` → `aria-labelledby` referents' text → associated `<label>` text → `title` → `placeholder` (editable elements only) → text content only under the `text` rule; every text read skips value-bearing elements — by tag (`input`, `textarea`, `select`, `output`, `meter`, `progress`, `script`, `style`), by `contenteditable`, **and by role** (`textbox`, `searchbox`, `combobox`, `listbox`, `option`, `spinbutton`, `slider`, `meter`, `progressbar`, `menuitem`, `menuitemradio`, `menuitemcheckbox`) or `aria-haspopup="listbox"` — as the root or as a descendant; an `aria-labelledby` referent that is the element itself or contains it is ignored (APG self-labelled combobox), so a wrapping label's embedded control values and a widget's displayed selection never enter a name. **Choice roles** (`option`, `menuitem`, `menuitemradio`, `menuitemcheckbox`) and native `select` records never carry the choice label: `option_index` + `option_count` from the nearest `select`/`listbox`/`menu` instead. `page.title` only for the top frame. `sensitive:true` ⇒ `value_len`, `text`, `placeholder` are **omitted** (not empty). `id` and `hooks` values pass through the §7 token rule. `hooks` keys ∈ {data-testid, data-test, data-test-id, data-cy, data-qa, data-automation-id}. `key` ∈ {Enter, Tab, Escape}.

**`net.jsonl`**: `{v, t, t_browser, tab, frame, req, method, type:"main_frame"|"sub_frame"|"xmlhttprequest"|"websocket", url, initiator, t_start, t_end?, status?, req_headers:[names], resp_headers:[names], resp_type, req_body?:{kind:"json",shape}|{kind:"form",fields}|{kind:"raw",size}, resp_body?:{kind:"json",shape}|{kind:"json",shape:"unparsable",size}|{kind:"text",size}|{kind:"skipped"|"truncated"|"undecodable",size?}, redirects?:[{status,to}], error?}`. URLs are the §7 URL type. Header values never. Body structure per §7.

**`nav.jsonl`**: `{v, t, tab, frame, kind:"committed"|"history", url, transition}`.


**`meta.json`**: `{schema_version:1, session, ref, agentId, conn, started_at, ended_at, geometry:[w,h], clock_offset_ms, layers:["input","dom","net","nav"], caps_hit:[...], name?, notes?}` (`open:true` only while unfinalized).

**`frames/`**: `NNNNN.png` keyframes referenced by `events.jsonl` `screenshot` records.

## 6. Export at stop: `steps.jsonl` and `timeline.md`

Clock: the recorder computes `t = t_browser + clock_offset_ms − t0` for every browser-layer record at export (`net` `t_start`/`t_end` likewise; an undecodable line in any layer fails the export — the recorder is the sole writer, so it is a bug, never data to skip), where `clock_offset_ms` is measured once at `record start` (recorder wall clock vs the browser's, via the `ctl ack:start` record) and written to `meta.json`.

A **step** = one input action (the spine; every `events.jsonl` click/key/typed record yields a step) + `dom`: the `dom.jsonl` record within ±150 ms whose tab is the focused window (typing → the `type` record for the focused element within [previous step, t + 600 ms]: the tap flushes a burst when the next non-printable key arrives while the extension emits `type` after its 400 ms debounce, so the pair lands after the step), else `null` with `reason ∈ {outside-browser, browser-chrome, no-listener, untrusted, late}` + `net`: records whose `initiator` frame matches and whose `t_start` ∈ [this step, next step), else the preceding step by time window; a record starting after the last step attaches to it when `t_start − t_last ≤ 5 s` (the request the last action fired), else collected under a final `unattributed` step + `frames`: nearest keyframe before/after. `narration` stays in the schema and is always `[]` in v0.3 (narration is in the chat; the archiver aligns chat messages with `timeline.md` by order).

`steps.jsonl`: `{v, i, t, action, dom, net:[...], frames:{before,after}, narration:[...]}`.

`timeline.md`: `# Recording <session>` header with `meta` summary; one line per step: `[mm:ss] click button "Save order" — /orders/new → POST /api/orders 201 json`; degraded: `[mm:ss] click at (x,y) — <page URL or "desktop">`; typing: `[mm:ss] type 12 chars into textbox "Customer name" (text field) — /orders/new`; a secret field (the D9 predicate): `[mm:ss] type into textbox "Password" (password field, secret, value not recorded)`, and its typing burst keeps no `len` in `steps.jsonl` or `events.jsonl` (the export removes it at stop); every page-derived string inside a **computed fence** (```` max(3, longest backtick run + 1) ````) or an escaped inline code span; footer `## Unattributed requests`.

`pull` layout (copied by `vncctl pull <ref> <session> <dest>`): `timeline.md`, `steps.jsonl`, `events.jsonl`, `dom.jsonl`, `net.jsonl`, `nav.jsonl`, `meta.json`. The pictures (`frames/`) stay with the recorder: they can show typed text and are deleted after its retention. `pull` refuses: malformed ids, missing dir, `meta.schema_version ≠ 1`, `meta.agentId ≠ $GUEST_INTERVIEWER_AGENT`.

## 7. Redaction rules (one vector file: `vectors/redact.json`, executed by extension, Go and vncctl tests)

- **Sensitivity predicate** (fields and keys, dropped in every mode): `type=password`; `autocomplete ∈ {current-password, new-password, one-time-code}` or `cc-*`; or the **normalised** name/id/placeholder/aria-label/title/**associated label**/**`aria-labelledby` referent text**/key matches (computed once per element from the uncapped inputs) — normalise = split camelCase, lowercase, collapse `[\s_-]+` to one space, then test `/(passw|passphrase|passcode|\bpass\b|\bpwd\b|\bpin\b|secret|token|bearer|\bauth\b|authorization|csrf|session ?id|signature|\botp\b|\bone ?time\b|\b2fa\b|\bmfa\b|verification ?code|\bssn\b|social ?security|credit ?card|card ?number|\bcvv\b|\bcvc\b|\biban\b|routing|account ?number|api ?key|private ?key)/` on the spaced form only (short tokens are word-anchored so `business_name`, `spot_price`, `phone_time` are not sensitive). Vectors are authored from this rule, not generated from an implementation.
- **Values**: never. `dom` `type` records carry `value_len` (absent for sensitive fields); tap `typed`/`clipboard` carry `len` only.
- **URL type**: `scheme://host/path?k1=…&k2=…`; userinfo dropped; path segments that are all digits, UUIDs, ≥ 16 chars of `[A-Za-z0-9_-]` containing ≥ 3 digits, ≥ 16 hex chars, ≥ 24 opaque chars, or containing `%` or `@` → `{id}`; inside any remaining token a digit run of ≥ 4 → `{n}` (`user-12345` → `user-{n}`); a `;param=` suffix → `;{id}` with the prefix reduced (this **token rule** also applies to element `id` and test-hook values in `dom` records); query parameter *names* only, each passed through the same token rule (a bare-token query becomes `{id}=…`); fragment dropped; `about:`/`blob:`/`data:`/`moz-extension:` → scheme only; applied to request URL, initiator, redirect targets, `Location`, `href`, page URL.
- **Body reducer** (content-type allowlist `application/json`, `*+json`, `application/x-www-form-urlencoded`, `multipart/form-data`, `text/plain`): JSON → key skeleton (key grammar `^[A-Za-z_$][A-Za-z0-9_$-]{0,63}$` else `<dynamic-key>`; values nested deeper than 8 object levels collapse to `…`; arrays → union of the first 8 elements; ≤ 64 keys per object; sensitive keys dropped); form → field names (+ filename/size for file parts); other → `{kind, size}`. Request bodies are decoded only if they parse as JSON (else `{kind:"raw", size}`), and only ≤ 256 KiB. **Response filter rules** (`webRequestBlocking` exists solely for `filterResponseData`): attach at `onHeadersReceived` only, only for allowlisted content types, only when `Content-Length` is absent or ≤ 256 KiB; every chunk is written to the page **before** it is buffered; at 256 KiB the filter `disconnect()`s (the rest streams to the page untouched) and the record says `truncated`; ≤ 16 concurrent filters / 4 MiB in flight, beyond which `skipped`; `onerror` → `disconnect()`; websocket responses are never filtered; **no listener ever returns a `BlockingResponse` other than `{}`** — no cancel, no redirect, no header change (tests: headers and body byte-identical through the filter; the only blocking listener is `onHeadersReceived`).
- **Headers**: names only, lowercased, ≤ 64.
- **Page strings**: ≤ 80 code points (no split surrogates); C0, C1, DEL, NBSP and every `\p{Cf}` (zero-width, bidi overrides, BOM) → space, whitespace collapsed; rendered only inside computed fences / code spans.
- **Events**: `isTrusted === true` only.

## 8. Configuration

| Key | Default | Meaning |
|---|---|---|
| `AOS_DESKTOP_PORT` | 18090 | public listener on `127.0.0.1` (§1) |
| `AOS_DESKTOP_MCP_PORT` | 18091 | MCP listener on `127.0.0.1`; must differ from the public port |
| `AOS_DESKTOP_MCP_CLIENTS` | — (required) | interviewer callers, `name:sha256hex` comma list (§2) |
| `AOS_DESKTOP_MCP_HOSTS` | — (empty → warning: no console can call the app-only tools) | MCP Apps host callers, same format |
| `AOS_DESKTOP_PUBLIC_ORIGIN` | — (required) | origin of the public listener as the browser sees it; yields the ticket `url` and `connectDomains` (§3) |
| `AOS_DESKTOP_POOL_SIZE` | 2 | number of `AOS_DESKTOP_WORKSPACES` entries offered (the first N); the rest are ignored (the slice-4 exclusivity gate sets 1) |
| `AOS_DESKTOP_IDLE_MINUTES` | 30 | lease idle timeout — idle = no WS connected AND no open recording for that long |
| `AOS_DESKTOP_RETENTION_DAYS` | 14 | purge from recording end |
| `AOS_DESKTOP_RECORDINGS_DIR` | `/var/lib/aos-desktop/recordings` | `0750 recorder:aos-desktop`, files `0640` |
| `AOS_DESKTOP_WORKSPACES` | `/var/lib/aos-desktop/ws/1,/var/lib/aos-desktop/ws/2` | per-workspace shared volume dirs (each with `rfb.sock` + `workspace.sock`); the pool |
| `AOS_DESKTOP_CONSOLE_DIR` | — (required) | holds the built single-file `index.html`, served as `ui://desktop/console` with the deployment flags rendered in |
| `CAMOUFOX_DIR` (build) | — | unpacked Camoufox release used as the workspace image's `camoufox` build context |

Secrets: none — the recorder holds token hashes only. Caller tokens live in each caller's own secret store.

The console's capture notice (D9), shown before Record, names: pictures of this desktop, where you click and the web pages it opens; that typed text can be seen in the pictures; what is not recorded (the person's own computer, camera, voice); who reads it; that the pictures are deleted after N days (`AOS_DESKTOP_RETENTION_DAYS`) and the written steps stay.

## 9. Test vectors and required tests

`vectors/redact.json`: entries `{fn, in, out}` with `fn ∈ {reduceUrl, reduceToken, skeleton, capText, isSensitiveKey, reduceFormData, headerNames}`. The **extension** implements all seven and its tests pass every vector. The **supervisor** and the **vncctl belt** are gates, not reducers: their tests execute the same file as a gate check — every `out` passes the reduced-shape validation, every `in` that differs from its `out` is refused (`isSensitiveKey` has no gate counterpart: its effect is the omitted fields, checked by the `sensitive:true` rule). Go tests: missing/wrong token and unknown path → identical 404; `tools/list` visibility and `resourceUri`; `open_desktop` twice → same handle; host token refused `open_desktop`; bad ref refused; another interviewer's, unknown and malformed handles → one identical refusal, the host may use any live handle; pool full → tool error and another interviewer's lease untouched, own idle lease evicted; ticket replay, unknown ticket and ticket for a gone connection → 401, no Origin / `Origin: null` accepted; ticket cap; disk quota; console resource MIME + `connectDomains`; ws-origin derivation; idle sweep frees only idle leases (incl. after a relay ended); lease after failed reset → refused; stitch from fixture layers, unmatched-dom step, unattributed net, fence with backticks in a name. Extension tests: vectors, `isTrusted` filter, listeners absent when idle, tee byte-identical (headers and body), cap → `truncated` with budget released, `text` absent on editable elements and on `type`/`key`, `select` carries no option label, records with a foreign nonce dropped by the supervisor, **DOM name tests**: a label wrapping a `select`/`textarea` contributes none of their content; an `<output>`/contenteditable `aria-labelledby` referent yields `""`; an APG self-labelled `role=combobox` yields only the external label; a `role=button aria-haspopup=listbox` trigger yields no `text`. Spike gate (0a): see the plan.

## 10. Agents' browsers

An agent works in its own browser and a person can take over the page it is on. One container per agent (`browser/`): Camoucat (Camoufox 159) headless, uid 10020, no capabilities, read-only root, its profile volume (`/profile`, logins and identity) mounted nowhere else, its own network behind the same egress filter (§4). The filter also rejects `100.64.0.0/10`, the tailnet. The browser starts on the first `open` and stops after `BROWSER_IDLE_MINUTES` (30) without an action or input; session cookies are saved and restored, because Firefox drops them at a stop. The launcher's anti-bot statistics are off (`DO_NOT_TRACK=1`).

**Callers.** `AOS_DESKTOP_MCP_AGENTS` (`<name>:<sha256>,…`) lists the agents; `AOS_DESKTOP_BROWSERS` (`<name>=<socket dir>,…`) gives each one its browser, and an agent without one stops the start. The token picks the browser: no tool takes an argument that names another. `tools/list` shows each role its own tools; a host sees all of them.

| Tool | Input | Notes |
|---|---|---|
| `browser_open` | `{url}` | http(s) only |
| `browser_read` | — | the accessibility tree as text; each usable element has a `ref`; values of password and one-time-code fields read `••••`; cut at 40 000 characters |
| `browser_click` `browser_select` `browser_type` | `{ref, …}` | `type` replaces the field's content |
| `browser_key` `browser_scroll` `browser_tabs` `browser_screenshot` | see `tools/list` | a new tab becomes the current one |
| `browser_show` | — | opens the live view (`{handle, view:"browser"}`) |
| `ask_human` | `{reason}` | the same, and shows the reason |

What an agent may do on a site is not this server's concern: there are no rules here.

**Live view.** A host calls `ws_ticket {handle, viewer?}` with a browser's handle. The ticket is bound to that browser and one `viewer` id, which the reply returns; the console sends it again on a reconnect. The socket is the public `/desktop/ws`. Out: JPEG frames (binary), `{"type":"state",running,url,title}`, `{"type":"control",you,human,reason}`. In: `{"type":"take"}`, `{"type":"hand_back"}`, and input (`mouse`, `wheel`, `key`, `text`). Frames are produced only while somebody watches.

**Control** (`recorder/internal/browser`). The agent or one viewer holds it.
- While a viewer holds it, every agent action, reading included, is refused with one fixed sentence that tells the agent to end its turn.
- `take` waits for the agent's running action to end; that action's result is dropped.
- Input from a viewer who does not hold control is dropped. Any viewer may take over from another.
- A lost connection does not give control back. An agent cannot take it back: it has no tool for that and gets no ticket.
- Input is never logged.

**Socket** `browser.sock` (group `aos-desktop`): `POST /act {action,…}` and `GET /view` (WebSocket). See `browser/service.py`.

Checks: `recorder/internal/browser` (gate), `tools/test-browser.sh` (the service against the real browser), `tools/browser-check.sh` (isolation and network, live).
