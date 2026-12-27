# Trace format reference


## Contents

- §5 Layer formats
- §6 Export layout (pull output)

Extracted from API.md §5 and §6. One hop — read this instead of the API contract.

## §5 Layer formats

### events.jsonl (input layer, from the RFB tap)

```
{v, t, type:"click"|"key"|"typed"|"clipboard"|"screenshot", x?, y?, button?, key?, len?, frame?}
```

- `typed` and `clipboard` carry `len` only (no text, no hash).
- `key` ∈ {Enter, Tab, Escape, F1–F12, Shift, Control, Alt, Meta, Backspace, Delete,
  ArrowUp, ArrowDown, ArrowLeft, ArrowRight, Home, End, PageUp, PageDown}
- Printable keysyms only ever aggregate into `typed.len`, never appear as `key`.

### dom.jsonl (from the extension via shim)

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
 geometry:[w,h], clock_offset_ms,
 layers:["input","dom","net","nav"], caps_hit:[...], name?, notes?}
```

`inv_tid` may appear in older recordings — tolerate, do not require.

## §6 Export layout (pull output)

`vncctl pull <ref> <session> <dest>` copies exactly:

```
<dest>/
  timeline.md       — human-readable timeline (§6 format)
  steps.jsonl       — structured steps (§6 format)
  events.jsonl      — input layer
  dom.jsonl         — dom layer
  net.jsonl         — net layer
  nav.jsonl         — nav layer
  meta.json         — manifest
```

The pictures (`frames/`) are not copied. They can show typed text, and the recorder deletes them after its
retention.

### steps.jsonl format (§6)

```
{v, i, t, action, dom, net:[...], frames:{before,after}, narration:[]}
```

- `i` is the 0-based step index (spine).
- `dom` is the matching dom record (±150 ms) or `null` with `reason`.
- `net` is the list of net records attributed to this step.
- `frames` is `{before: "NNNNN.png", after: "NNNNN.png"}`.
- `narration` is always `[]` in v0.3; narration is in the interview chat, not in the recording.

### timeline.md format (§6)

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
