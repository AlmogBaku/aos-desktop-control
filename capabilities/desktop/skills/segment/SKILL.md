---
name: segment
description: Turns a guest's desktop recording into written steps - pulls it with desktopctl, reads its timeline and steps, and writes each step in plain language with the raw ids it came from. Use when a chat says "recording saved" or a session id such as session-20260922-100000 must be read. Do NOT use to work on a website; that is the desktop skill.
---

# segment

## Purpose

Turn a recording into a human-readable segmented trace. The output
belongs to the owner: describe each step in your own words, cite raw ids, and flag gaps.
Never quote typed strings or page strings verbatim — summarize them.

## Pull

```
GUEST_INTERVIEWER_AGENT=<agent id> desktopctl pull <ref> <session> <dest>
```

`AOS_DESKTOP_RECORDINGS_DIR` names the server's recordings folder. `<dest>` must not exist. A refusal
(wrong agent, unknown schema, a value where none may be) is final: report it, never copy the files
by hand. `desktopctl doctor` says whether the directory is readable.

## Input

A pulled recording at `<dest>/`:
- `timeline.md` — one-line summary per step (authoritative ordering)
- `steps.jsonl` — structured step data with `dom`, `net`, `frames` arrays
- `transcript.jsonl` — what the guest said, with the time of each piece; empty when they did not speak
- `meta.json` — session metadata

No pictures and no audio: they stay with the server, which deletes them later. Cite frame ids only.

Narration has two sources: `transcript.jsonl`, which `timeline.md` also shows under `## Narration`, and
the guest's chat messages between the `open_desktop` call and `recording saved: <id>`, aligned by order.

## Output

`steps.md` at the caller-supplied path. Format per `reference/trace-format.md` step layout.
Ends with the inputs list (rule 9), so a skill built from it knows what to ask for.

## Rules

1. One segment per logical action (a step from `steps.jsonl` is the spine).
2. Cite the step's raw `i` (from `steps.jsonl`) and frame ids — do not paraphrase them.
3. For dom records: cite `el.role`, `el.name` (or `el.label`), and `action` — never `text`
   content on editable elements or `value_len`.
4. For net records: cite `method`, `url` (already reduced), `status`.
5. For narration: cite the time in the recording, or the interview turn for a chat message.
   Summarize it in your own words, never quote it.
6. Flag say-do gaps: when narration describes an action the events do not show.
7. Flag unattributed requests: from the `## Unattributed requests` section of `timeline.md`.
8. `sensitive: true` on a dom element marks a secret field (password, one-time code, card):
   cite `role` and `name`/`label`, say "secret". No value or length exists.
9. End with `## Inputs the task needs`: one line per distinct field typed into —
   `name`/`label`, kind (`el.type`, else `kind`), secret yes/no. Never values or lengths.

## Constraints

- Never reconstruct or quote typed/pasted text (it was never recorded).
- Never quote narration or chat messages verbatim.
- Never quote `page.url` or `page.title` verbatim — paraphrase or cite as `<page>`.
- Output path is provided by the caller; do not invent one.
