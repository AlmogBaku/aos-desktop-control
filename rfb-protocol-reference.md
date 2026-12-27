# RFB (VNC) Protocol Reference

Working reference for the RFB protocol as it pertains to this project: a Go WebSocket↔TCP
proxy in front of TigerVNC `Xvnc` (security type **None**, depth **24**), with noVNC in the
browser. Compiled from RFC 6143, the community `rfbproto/rfbproto` (`rfbproto.rst`), and the
TigerVNC (`CConnection.cxx`) / noVNC (`core/rfb.js`) sources.

> **Why this doc exists:** if we ever parse RFB ourselves (e.g. to *tap* client→server input
> events while relaying, or to grab framebuffer screenshots from our own client connection),
> these are the exact wire formats and the non-obvious pitfalls. All integers are **big-endian**
> (MSB first). Types: U8/U16/U32 unsigned, S32 signed.

---

## 1. Connection lifecycle

```
TCP connect
   │
   ▼
ProtocolVersion   server → client : 12 bytes "RFB 003.00x\n"
                  client → server : 12 bytes  (client echoes its chosen version)
   │
   ▼
Security          (version-dependent — see §3)
   │
   ▼
SecurityResult    server → client : U32 status   ← PRESENT/ABSENT depends on version+type (§3)
   │
   ▼
ClientInit        client → server : 1 byte  shared-flag
   │
   ▼
ServerInit        server → client : 24 + name-length bytes (§4)
   │
   ▼
═══ message exchange phase ═══   (client→server §5, server→client §6)
```

The handshake flows in **both directions**. A proxy/tap that only watches client→server cannot
reliably locate where the message phase begins — it must at least track the server→client
handshake (version offered, whether SecurityResult was sent, ServerInit length).

---

## 2. ProtocolVersion (handshake step 1)

- Exactly **12 bytes**, ASCII, form `RFB xxx.yyy\n` (final byte `0x0a`), zero-padded numbers.
  - Example: `RFB 003.008\n` = `52 46 42 20 30 30 33 2E 30 30 38 0A`.
- Official versions: **3.3, 3.7, 3.8**. Server sends the highest it supports; client replies with
  the version it chooses (≤ server's).
- **TigerVNC**: offers **3.8**; normalizes 3.0–3.6 → 3.3, caps anything > 3.8 down to 3.8.
- **noVNC**: `_rfbMaxVersion = 3.8`; caps higher server versions to 3.8.
- **Our stack therefore negotiates 3.8.** The 3.3/3.7 branches below are only reachable with a
  non-noVNC client (native viewer) or a legacy server — handle defensively, but they won't fire
  in the default browser path.

---

## 3. Security + SecurityResult (handshake steps 2–3) — THE version trap

### Security negotiation
- **3.7 / 3.8**: server sends `U8 number-of-security-types` then that many `U8` type values;
  client replies with **one `U8`** (its chosen type). `None = 1`, `VNCAuth = 2`.
- **3.3**: server sends a single **`U32`** security-type; the client does **not** choose.

### SecurityResult — present or absent?
`SecurityResult` = `U32` status (`0 = OK`, `1 = failed`).

| Version | Security type None (1) | Other types |
|---|---|---|
| **3.8** | **SENT** (status 0) | sent |
| **3.7** | **OMITTED** — server proceeds directly to ClientInit/ServerInit | sent |
| **3.3** | **OMITTED** for None | sent |

> ⚠️ **This is the #1 handshake desync risk.** Under 3.3/3.7 with type None, there is **no**
> 4-byte SecurityResult — if you read one anyway, every subsequent byte shifts by 4 and the
> whole stream desyncs. Branch on the parsed minor version: read SecurityResult only when
> `minor >= 8` **or** the selected type ≠ None. (RFC 6143 App. A.1 & A.2.)
>
> In our TigerVNC↔noVNC stack the negotiated version is 3.8, so SecurityResult **is** present
> for None — but keep the branch for robustness with native viewers.

---

## 4. ServerInit (handshake step 5)

| Offset | Size | Type | Field |
|---|---|---|---|
| 0 | 2 | U16 | framebuffer-width |
| 2 | 2 | U16 | framebuffer-height |
| 4 | 16 | PIXEL_FORMAT | server-pixel-format (§7) |
| 20 | 4 | U32 | name-length |
| 24 | name-length | U8[] | name-string |

Variable-length: read `name-length` at offset 20 before you know the total (24 + name-length).

> Defensive note: if the **Tight** security type were negotiated, ServerInit gains a trailing
> capabilities block. Not reachable in our None stack, but don't hard-assume the message ends at
> 24 + name-length if you ever see Tight security.

---

## 5. Client → server messages (the input we'd tap)

Each begins with a 1-byte `message-type`.

| Type | Name | Length | We care? |
|---|---|---|---|
| 0 | SetPixelFormat | 20 (fixed) | frame only |
| 2 | SetEncodings | 4 + 4·N (variable) | frame only* |
| 3 | FramebufferUpdateRequest | 10 (fixed) | frame only |
| 4 | **KeyEvent** | 8 (fixed) | **yes — keystrokes** |
| 5 | **PointerEvent** | 6 (or 7) | **yes — clicks/move** |
| 6 | **ClientCutText** | 8 + length (variable) | **yes — clipboard** |

\* *SetEncodings tells us which pseudo-encodings the client negotiated (Extended Clipboard,
ExtendedMouseButtons) — which in turn changes the framing of types 5 and 6 (see traps).*

### SetPixelFormat (type 0) — fixed 20 bytes
| Off | Size | Type | Field |
|---|---|---|---|
| 0 | 1 | U8 | message-type = 0 |
| 1 | 3 | — | padding |
| 4 | 16 | PIXEL_FORMAT | pixel-format |

### SetEncodings (type 2) — variable, 4 + 4·N
| Off | Size | Type | Field |
|---|---|---|---|
| 0 | 1 | U8 | message-type = 2 |
| 1 | 1 | — | padding |
| 2 | 2 | U16 | number-of-encodings = N |
| 4 | 4·N | S32[] | encoding-types |

Read N at offset 2 → total = `4 + 4·N`. Watch the encoding IDs for:
- `0xC0A1E5CE` **Extended Clipboard** → ClientCutText length becomes signed (trap #1).
- ExtendedMouseButtons → PointerEvent may be 7 bytes (trap #2).

### FramebufferUpdateRequest (type 3) — fixed 10 bytes
| Off | Size | Type | Field |
|---|---|---|---|
| 0 | 1 | U8 | message-type = 3 |
| 1 | 1 | U8 | incremental (0 = full) |
| 2 | 2 | U16 | x |
| 4 | 2 | U16 | y |
| 6 | 2 | U16 | width |
| 8 | 2 | U16 | height |

### KeyEvent (type 4) — fixed 8 bytes
| Off | Size | Type | Field |
|---|---|---|---|
| 0 | 1 | U8 | message-type = 4 |
| 1 | 1 | U8 | down-flag (nonzero = pressed) |
| 2 | 2 | — | padding |
| 4 | 4 | U32 | key = **X11 keysym** |

> The key is an **X11 keysym directly** (e.g. `0x0061` = 'a', `0xFF0D` = Return, `0xFFE1` =
> Shift_L). No keycode→keysym map needed — this makes text reconstruction *simpler* than the
> X-RECORD path, which works in keycodes. Track Shift/CapsLock/Ctrl/Alt from their keysym
> down/up to pick the right character.

### PointerEvent (type 5) — fixed 6 bytes (7 with ExtendedMouseButtons)
| Off | Size | Type | Field |
|---|---|---|---|
| 0 | 1 | U8 | message-type = 5 |
| 1 | 1 | U8 | button-mask |
| 2 | 2 | U16 | x |
| 4 | 2 | U16 | y |

**button-mask bits** (1 = pressed): bit0 = btn1 left, bit1 = btn2 middle, bit2 = btn3 right,
bit3 = wheel-up, bit4 = wheel-down, bit5/6 = wheel left/right, bit7 = btn8. RFC formally defines
only buttons 1–3; the wheel-on-4–7 mapping (press+release per scroll tick) is X11/community
convention. With **ExtendedMouseButtons** negotiated, a 7th byte (`extended-button-mask`) may
follow — don't hard-assume 6 (trap #2).

### ClientCutText (type 6) — variable, 8 + length
| Off | Size | Type | Field |
|---|---|---|---|
| 0 | 1 | U8 | message-type = 6 |
| 1 | 3 | — | padding |
| 4 | 4 | U32/**S32** | length |
| 8 | length | U8[] | text (ISO 8859-1 / Latin-1, bare LF) |

> ⚠️ **Trap #1 (worst desync risk):** with the **Extended Clipboard** pseudo-encoding negotiated
> (noVNC + TigerVNC both support it), `length` is **signed**. A **negative** value signals the
> extended format, where `abs(length)` is the number of following bytes. If you read it as plain
> `U32` and the high bit is set, you try to consume ~4 GB → permanent stream desync. **Always read
> as `int32` and frame on `abs(length)`.** The extended payload is opaque to a tap — you only need
> to *frame* it, not parse it.

---

## 6. Server → client messages (what a screenshot client decodes)

| Type | Name |
|---|---|
| 0 | FramebufferUpdate (rectangles, each with an encoding — §8) |
| 1 | SetColourMapEntries |
| 2 | Bell |
| 3 | ServerCutText |

For screenshots we send a non-incremental `FramebufferUpdateRequest` for the full size, then
read a `FramebufferUpdate`: U8 type=0, 1 pad, U16 number-of-rectangles, then each rectangle =
U16 x, U16 y, U16 w, U16 h, S32 encoding-type, followed by encoding-specific pixel data.

---

## 7. PIXEL_FORMAT (16 bytes) — embedded in SetPixelFormat & ServerInit

| Off | Size | Type | Field |
|---|---|---|---|
| 0 | 1 | U8 | bits-per-pixel (8/16/32) |
| 1 | 1 | U8 | depth |
| 2 | 1 | U8 | big-endian-flag (governs **pixel data** byte order only) |
| 3 | 1 | U8 | true-colour-flag |
| 4 | 2 | U16 | red-max |
| 6 | 2 | U16 | green-max |
| 8 | 2 | U16 | blue-max |
| 10 | 1 | U8 | red-shift |
| 11 | 1 | U8 | green-shift |
| 12 | 1 | U8 | blue-shift |
| 13 | 3 | — | padding |

Our Xvnc runs **depth 24** → typically 32 bpp ZPixmap laid out **BGRX**; converting to RGB is a
byte-swap (the existing `tools/record-session.py` `grab()` does exactly this:
`Image.frombytes("RGB", (w,h), data, "raw", "BGRX")`). The `big-endian-flag` affects **pixel
data only** — it never changes the big-endian framing of protocol integers.

---

## 8. Encodings (relevant if we decode the framebuffer ourselves)

| Encoding | ID | Notes |
|---|---|---|
| Raw | 0 | Uncompressed pixels. TigerVNC honors a Raw-only `SetEncodings` → trivial to blit. |
| CopyRect | 1 | Copy a rectangle from elsewhere in the framebuffer. |
| RRE | 2 | Rise-and-run-length. |
| Hextile | 5 | 16×16 tiles. |
| ZRLE | 16 | Zlib + RLE. |
| Tight | 7 | zlib + JPEG; TigerVNC's preferred efficient encoding. |
| TightPNG | -260 | Tight variant with PNG. |
| *pseudo* cursor / desktop-size / Extended Clipboard (`0xC0A1E5CE`) / ExtendedMouseButtons | — | Not real pixels; modify behavior/state. |

For a screenshot client, simplest robust path: either decode the full set (library) or force
`SetEncodings([Raw])` (TigerVNC obliges) and blit Raw → `image.RGBA`.

---

## 9. Go library landscape (researched 2026-06)

### Tap / proxy / message parsing (client→server)
| Lib | Stars | Last commit | License | Parses RFB? | Verdict |
|---|---|---|---|---|---|
| `amitbet/vncproxy` | 231 | 2020-01 | MIT | **Yes** (Msg structs + listener tap pattern) | Best reference; assumes 3.8 only; frozen. **Lift its structs, don't depend.** |
| `msquee/go-websockify` | 44 | 2020-12 | MIT | No (byte pump) | Transport reference only. |
| `ruzhila/websockify-go` | 6 | 2024-05 | BSD-3 | No (~100 LOC byte pump) | Clean minimal transport skeleton. |

`vncproxy` has correct `MsgKeyEvent`/`MsgPointerEvent`/`MsgClientCutText` structs and an
`RfbReadHelper`/`RfbSegment`/`MultiListener` "observe-typed-message-then-forward" tap that is
almost exactly the tap-while-relay pattern. **Footgun:** its `MsgClientCutText.Read` reads
pad/length/text in separate `binary.Read` calls (struct has a variable slice) — copy the
*method*, not just the struct. It hard-assumes RFB 3.8 (no 3.3/3.7 SecurityResult-for-None
branch).

### Framebuffer client → image (screenshots)
| Lib | Stars | Last commit | License | Encodings | → `image.Image`? | Verdict |
|---|---|---|---|---|---|---|
| `amitbet/vnc2video` | 176 | 2019-06 | MIT | Raw/CopyRect/RRE/Hextile/ZRLE/Tight | **Yes** (`SetTargetImage(draw.Image)`) | **Best fit (5/5)**; stale but complete; `ClientAuthNone{}` works. |
| `kward/go-vnc` | 55 | **2026-05** | MIT | Raw + DesktopSize only | No (`[]Color`) | Maintained fallback; force Raw + ~30 LOC convert. |
| `mitchellh/go-vnc` | 303 | 2015 (archived) | MIT | Raw only | No | Avoid (archived ancestor). |
| `unistack/go-rfb` (`vtolstov/go-vnc`) | 23 | 2020 | MIT | Raw/Tight/TightPNG/CopyRect | weak | Zero-dep middle option; weaker image ergonomics. |

> `vnc2video` caveat: its own `RGBImage.ColorModel()` returns nil — supply a stdlib
> `image.NewRGBA(...)` as the target instead (as its example does). Its only dependency
> (`icza/mjpeg`) is unused on the screenshot path.

---

## 10. Building a streaming tap (if we go that route)

The hard part isn't the byte layouts — it's that **RFB messages do not align to TCP/WebSocket
frame boundaries**. Any field (even the 1-byte type, even mid-PIXEL_FORMAT) can split across
chunks; one chunk may contain zero, one, or many whole messages plus a partial tail.

**Recommended structure — stateful streaming framer fed arbitrary chunks:**
1. **Accumulating buffer** (managed `[]byte` + read offset, or `bytes.Buffer`). Never blocks.
2. **Phase state machine**: `ProtocolVersion → Security → SecurityResult? → ClientInit →
   ServerInit → Messages`. Track direction per handshake field (Security/ServerInit are
   server→client; version reply/ClientInit are client→server).
3. **Peek, don't consume**: read the type byte (and inner count/length for variable msgs) to
   compute full size; if the buffer lacks the full message, **return and wait**.
4. **Consume exactly one**, emit event for types 4/5/6, advance cursor, **loop**.
5. **Relay independently**: forward raw bytes immediately; feed a *copy* to the framer (e.g.
   `io.TeeReader`, or inspect-between-ReadMessage-and-Write). Parsing must **never gate relaying**
   — push parse work off the hot path via a buffered channel so a slow/erroring parser can't
   stall the desktop. **A passive tap means a framing bug corrupts the recording, never the live
   session.**

**Size sentinels:**
- type 0 → 20 · type 3 → 10 · type 4 → 8 · type 5 → 6 (or 7 if ExtendedMouseButtons)
- type 2 → ≥4, then `4 + 4·N` (N = U16 @2)
- type 6 → ≥8, then `8 + abs(int32 @4)`  ← signed!
- **unknown type → cannot safely resync; tear down rather than guess a length.**

Rough size: ~250–450 LOC for handshake + framer + the 3 decoded messages (excl. tests). Std-lib
only: `encoding/binary` (`BigEndian.Uint16/Uint32`, then `int32(v)` for the signed clipboard
length). Prefer a manual buffer over `bufio` (which blocks).

---

## 11. Consolidated pitfalls checklist

1. **Signed ClientCutText length** (Extended Clipboard) — read `int32`, frame on `abs()`. *Worst
   desync risk; both noVNC & TigerVNC negotiate Extended Clipboard.*
2. **SecurityResult version branch** — absent for None under 3.3/3.7, present under 3.8. Branch on
   parsed minor version. (Won't fire in noVNC↔TigerVNC = 3.8, but native viewers can.)
3. **Variable-length framing** — SetEncodings (`4+4·N`) and ClientCutText (`8+len`): read the
   inner field before declaring the message complete.
4. **PointerEvent 7-byte variant** — ExtendedMouseButtons adds a trailing byte.
5. **Partial reads across chunks** — accumulate-and-peek; never assume a chunk is message-aligned.
6. **Multiple messages per chunk** — loop `tryConsume` until a partial remains.
7. **Never block the relay** — decouple parse from forward; a passive tap keeps bugs out of the
   live session.
8. **Endianness** — all protocol integers big-endian; `big-endian-flag` is pixel-data only.
9. **Unknown message type** — fatal desync; tear down, don't guess.

---

## 12. Sources

- **RFC 6143** — "The Remote Framebuffer Protocol" (rfc-editor.org / datatracker), §7.1–7.5,
  Appendices A.1/A.2 (version differences).
- **`rfbproto/rfbproto`** `rfbproto.rst` — variable-length messages, Extended Clipboard
  pseudo-encoding (`0xC0A1E5CE`), ExtendedMouseButtons.
- **TigerVNC** `common/rfb/CConnection.cxx` — version capping/normalization.
- **noVNC** `core/rfb.js` — `_rfbMaxVersion = 3.8`, subprotocol `binary`, RFB class.
- Go libs surveyed: `amitbet/vncproxy`, `amitbet/vnc2video`, `kward/go-vnc`,
  `mitchellh/go-vnc` (archived), `unistack/go-rfb`, `msquee/go-websockify`,
  `ruzhila/websockify-go`.
</content>
