# Trace format reference

## Contents

- Layer formats
- Export layout (pull output)

The contract is API.md in the repository; this is the part a reader needs.

## Layer formats

### events.jsonl (the person's input)

```
{v, t, type:"click"|"key"|"typed"|"clipboard"|"upload"|"download"|"screenshot", x?, y?, button?, key?, len?, frame?}
```

- `typed`, `clipboard`, `upload` and `download` carry `len` only: no text, no hash, no file name.
- No `len` on `typed` means a secret or an unknown field.
- `key` ∈ {Enter, Tab, Escape, F1–F12, Shift, Control, Alt, Meta, Backspace, Delete,
  ArrowUp, ArrowDown, ArrowLeft, ArrowRight, Home, End, PageUp, PageDown}
- Printable keysyms only ever aggregate into `typed.len`, never appear as `key`.

### dom.jsonl (from the recorder extension)

```
{v, t, t_browser, tab, frame_id, action:"click"|"type"|"select"|"toggle"|"submit"|"key",
 page:{top, url, title},
 el:{role, name, tag, id, attr_name, type, hooks:{}, label, placeholder, text, href,
     box:[x,y,w,h], sensitive},
 x?, y?, sx?, sy?, dpr?, value_len?, kind?, option_index?, option_count?,
 checked?, key?, ctrl?, alt?, shift?, meta?}
```

- Strings ≤ 80 printable chars.
- `text` is a label, never a value: present only when the element is not editable
  AND its role ∈ {button, link, menuitem, menuitemcheckbox, menuitemradio, tab, option,
  checkbox, radio, switch, heading, columnheader, rowheader} AND the action is not `type`/`key`.
- `select` records carry `option_index` + `option_count`, never the option label.
- `page.title` only for the top frame.
- `sensitive: true` ⇒ no `value_len`, `text`, `placeholder`.
- `key` ∈ {Enter, Tab, Escape}
- `hooks` keys ∈ {data-testid, data-test, data-test-id, data-cy, data-qa, data-automation-id}

### net.jsonl

```
{v, t, t_browser, tab, frame, req, method, type, url, initiator,
 t_start, t_end?, status?, req_headers:[names], resp_headers:[names], resp_type,
 req_body?:{kind:"json",shape}|{kind:"form",fields}|{kind:"raw",size},
 resp_body?:{kind:"json",shape}|{kind:"text",size}|{kind:"skipped"|"truncated"|"undecodable",size?},
 redirects?:[{status,to}], error?}
```

- URLs are reduced (path id segments → `{id}`, userinfo dropped, fragment dropped).
- Header values never present; names only, lowercased.

### nav.jsonl

```
{v, t, tab, frame, kind:"committed"|"history", url, transition}
```

### meta.json

```
{schema_version:1, session, ref, agentId, started_at, ended_at,
 clock_offset_ms, layers:["input","dom","net","nav","speech"], caps_hit:[...]}
```

`caps_hit` names what is missing: a limit, a piece of speech that did not become text, or `cut off` after a crash.

### transcript.jsonl

```
{v, t, text}
```

One line per piece of speech. `t` is when the piece began.

## Export layout (pull output)

`desktopctl pull <ref> <session> <dest>` copies exactly:

```
<dest>/
  timeline.md       — human-readable timeline
  steps.jsonl       — structured steps
  events.jsonl      — input layer
  dom.jsonl         — dom layer
  net.jsonl         — net layer
  nav.jsonl         — nav layer
  transcript.jsonl  — what the person said
  meta.json         — manifest
```

The pictures (`frames/`) and the audio are not copied. The server deletes them later.

### steps.jsonl

```
{v, i, t, action, dom, net:[...], frames:{before,after}, narration:[{t, text}]}
```

- `i` is the 0-based step index (spine).
- `dom` is the matching dom record (±150 ms) or `null` with `reason`.
- `net` is the list of net records attributed to this step.
- `frames` is `{before: "NNNNNN.png", after: "NNNNNN.png"}`.
- `narration` is what the person said between this step and the next.

### timeline.md

```
# Recording <session>

<meta summary>

[mm:ss] click button "Save order" — /orders/new → POST /api/orders 201 json
[mm:ss] click at (x,y) — <page URL or "desktop">
[mm:ss] type 12 chars into textbox "Customer name" (text field) — /orders/new
[mm:ss] type into textbox "Password" (password field, secret, value not recorded) — /login

## Unattributed requests
<net records not attributed to any step>
```

A secret field's typing step has no `len` in `steps.jsonl` or `events.jsonl`.

Page-derived strings appear inside computed fences (``` max(3, longest backtick run+1) ```)
or escaped inline code spans.
