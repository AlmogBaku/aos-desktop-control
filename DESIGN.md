---
name: aos-desktop
description: A calm, embedded operator console for supervised desktop recording.
---

# Design System: aos-desktop

## Overview

**Creative North Star: "The Calm Instrument Panel"**

The console is a purposeful, narrow-scope surface: it hosts a remote desktop
(via noVNC) and supports one recording workflow. Visual language inherits from
aos-ui's shared token layer (`tokens.css`), keeping the console in the same
calm, provider-neutral register. The recording-state cues (live indicator, red
wash) are the only local additions to that palette.

**Key Characteristics:**

- The remote desktop dominates; the toolbar is a minimal control strip.
- Recording state is signalled with color and text together — never color alone.
- Theme (light/dark) and direction (LTR/RTL) are first-class states driven by
  the parent page's `init` message; the console applies them to `<html>` on
  arrival.
- The surface is always embedded inside an `<iframe>` managed by `SurfaceFrame`
  (aos-ui); when loaded top-level it renders an inert shell.

**The Calm-Under-Complexity Rule** (inherited from aos-ui): use hierarchy,
spacing, and semantic state before adding visual treatment.

## Colors

Base palette tokens are aos-ui's `tokens.css` names. At runtime the MCP Apps host supplies their
values (host context `styles.variables`); `index.html` inlines defaults for a host that sends none.
Nothing is linked remotely.
`styles.css` defines only console-specific additions not present in the shared
palette:

| Token | Role |
|---|---|
| `--surface-sunk` | Canvas behind the VNC viewport |
| `--rec` / `--rec-ink` / `--rec-wash` | Live recording indicator / text / header wash |
| `--primary-wash` / `--primary-ink` | Tint states derived from `--primary` |
| `--accent-teal` | Connection pill dot |
| `--warning-ink` | Readable warning text on card backgrounds |

Dark-mode variants for all console tokens are declared in `.dark {}` in
`styles.css`, mirroring the light values at appropriate luminance.

**One-Accent Rule (inherited):** `--primary` (violet) is reserved for committed
actions and focus. The recording red (`--rec`) is a semantic state signal, not
a decorative accent.

## Typography

Inherits `--font-sans` and `--font-mono` from `tokens.css` (Inter + system
fallbacks; SFMono for mono). Hebrew (`lang="he"`) overrides `--font-sans` to
`Arial, ui-sans-serif` per the aos-ui convention. The console does not import
any additional webfonts.

## Layout

The console is a single full-height column (`h-dvh flex-col`):

- **Toolbar** (fixed 48 px strip) — Record/Stop/timer/connection pill.
- **Main** (flex-1, `min-h-0`) — VNC canvas fills the remainder; `WorkspaceState`
  overlays it while not yet connected.

The VncScreen is intentionally isolated with `memo`; it must not be remounted
by toolbar timer ticks or other parent state changes.

## Console

### Recording page

The recording page is the only page in this surface. It has two phases:

**Idle:** The toolbar shows the **Record** button (violet primary). The VNC
canvas shows the remote desktop. `WorkspaceState` overlays while the ticket
fetch or WS handshake is pending.

**Active recording:** The toolbar background transitions to `--rec-wash`. A
live indicator dot (`--rec`), the label "Recording", and a running `mm:ss`
timer appear. The **Stop** button replaces Record. An optional session-name
field and notes popover allow the operator to annotate the session locally.
After **Stop** completes, `api.stop()` posts `recording.saved` to the parent
frame via `aos.surface.v1`.

**StartRecordingDialog:** A modal with the capture notice and two actions —
"Start recording" (primary, violet) and "Not now" (secondary). The notice is
built from the retention days the recorder renders into the page at serve time. No session-name
input, no mic gate, no clinical text.

**Inert shell:** When the page loads top-level (no parent) or when `init` does
not arrive within 10 s, the console shows a single centered sentence:
"This surface opens inside an interview." Nothing else is rendered; no API
calls are made.

### State signals

| State | Visual cue |
|---|---|
| Connecting to WS | `WorkspaceState` spinner overlay, toolbar pill "Reconnecting…" (amber) |
| Connected | Overlay hidden; pill dot teal |
| Disconnected | `WorkspaceState` drop banner (assertive aria-live), "Reconnect" button |
| WS replaced (4001) | Toast: "This desktop was opened in another tab." |
| Pool exhausted (409) | Inline error: "No desktop is available right now — try again in a minute." |
| Token expired (401) | Inline error: "Session expired — please return to the interview." |

### Token security

- The surface token arrives via `postMessage` (`init`) and is held in module
  memory only. It is never written to `localStorage`, `sessionStorage`, or
  cookies, and never appears in a URL.
- The WS ticket is a single-use credential that does appear in the WS query
  string (`?ticket=…`) per `API.md §1`; the recorder strips query strings from
  all log lines. No other URL carries the ticket.
- All REST calls use `credentials: "omit"`.

## Themes

`data-theme="light|dark"` is set on `<html>` by `App` on every `init` message.
The `.dark` class is toggled in sync so `tokens.css`'s `.dark {}` rules apply.
`dir="rtl"` is set when `lang === "he"`.

## Do's and Don'ts

- **Do** use `var(--primary)`, `var(--foreground)`, etc. from `tokens.css` for
  all UI color. Introduce a new console token only for a genuinely local concept.
- **Do** preserve the VncScreen `memo` boundary; never let parent state churn
  re-mount it.
- **Do** use logical CSS properties so the layout stays correct in RTL.
- **Don't** introduce hard-coded hex colors in `.tsx` or `.css` files.
- **Don't** write the token or ticket to any persistent browser storage.
- **Don't** log the token or ticket; strip them from any `console.log`.
