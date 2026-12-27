"""Belt check for pulled recordings.

Verifies dom.jsonl, net.jsonl, nav.jsonl, events.jsonl:
  - URL fields are reduced (≤ 2 KiB, correct scheme, no fragment, no leaked values,
    no unreplaced opaque path segments) — mirrors reducedURL from supervisor/proto.go
  - Token fields (el.id, el.hooks.*) are reduced (no long digit runs, no opaque tokens)
    — mirrors reducedToken from supervisor/proto.go
  - All other strings ≤ 80 code points, no C0/C1 controls or Unicode format chars (Cf)
    — mirrors capText / boundedString from supervisor/proto.go
  - text-as-label rule: el.text only on non-editable elements, label roles, non-type actions
  - sensitive: true ⇒ no text, no placeholder, no value_len in the record
  - Header fields carry names only (no ':' or '=')
  - Body fields have only kind + shape|fields|size
  - No `value` fields in events or dom
  - No `option` field in dom records
  - key values within the API.md §5 allowlist for their layer
Fails loudly on any violation; does not fix or skip.
"""
from __future__ import annotations

import json
import re
import unicodedata
from pathlib import Path
from typing import Any

# ---------------------------------------------------------------------------
# Compiled patterns — mirror supervisor/proto.go exactly
# ---------------------------------------------------------------------------

# §7 reduced URL shape: scheme://host[/path][?k=…&k=…] — values must be literal "…",
# no fragment, no userinfo.
_REDUCED_URL_RE = re.compile(
    r'^[a-z][a-z0-9+.-]*:(//[^/?#@\s]{1,253}(/[^/?#\s]*)*'
    r'(\?[^=&#\s]+=…(&[^=&#\s]+=…)*)?)?$'
)

# Unreplaced opaque run detector, applied inside every path segment (digit run ≥ 4, hex ≥ 16,
# word-char ≥ 24); plus: a segment of ≥ 16 chars holding ≥ 3 digits (mirrors proto.go reducedSegment).
_OPAQUE_RUN_RE = re.compile(r'\d{4,}|[0-9a-f]{16,}|[A-Za-z0-9_-]{24,}')
_DIGIT_RE = re.compile(r'\d')
_WORD_SEG_RE = re.compile(r'^[A-Za-z0-9_-]+$')  # the 16/3 rule applies to word segments only (§7)
_MAX_SHAPE_KEYS_PER_OBJECT = 64  # §7: the reducer keeps ≤ 64 keys per object


def _reduced_segment(seg: str) -> bool:
    if seg in ("{id}", "{n}"):
        return True
    if _OPAQUE_RUN_RE.search(seg):
        return False
    return not (len(seg) >= 16 and _WORD_SEG_RE.match(seg) and len(_DIGIT_RE.findall(seg)) >= 3)

# Token: run of ≥ 4 decimal digits.
_TOKEN_DIGIT_RE = re.compile(r'\d{4,}')

# Skeleton key grammar.
_KEY_GRAMMAR_RE = re.compile(
    r'^[A-Za-z_$][A-Za-z0-9_$-]{0,63}$|^<dynamic-key>$|^…$'
)

# ---------------------------------------------------------------------------
# API.md §5: known fields per layer (mirrors proto.go onlyKeys); anything else is refused
# ---------------------------------------------------------------------------

_EVENTS_KEYS = frozenset({"v", "t", "type", "x", "y", "button", "key", "len", "ended_by", "frame", "reason", "error",
                          "ref", "conn", "layer"})
_EVENTS_VALUE_TYPES = frozenset({"typed", "clipboard"})  # carry len only: no text, no hash
_DOM_KEYS = frozenset({"v", "t", "t_browser", "tab", "frame_id", "action", "page", "el", "x", "y", "sx", "sy", "button",
                       "dpr", "value_len", "kind", "option_index", "option_count", "checked", "key", "ctrl", "alt",
                       "shift", "meta", "ref", "conn", "layer"})
_DOM_EL_KEYS = frozenset({"role", "name", "tag", "id", "attr_name", "type", "hooks", "label", "placeholder", "text",
                          "href", "box", "sensitive", "option_index", "option_count"})
_DOM_PAGE_KEYS = frozenset({"top", "url", "title"})
_NET_KEYS = frozenset({"v", "t", "t_browser", "tab", "frame", "req", "method", "type", "url", "initiator", "t_start",
                       "t_end", "status", "req_headers", "resp_headers", "resp_type", "req_body", "resp_body",
                       "redirects", "error", "ref", "conn", "layer"})
_NAV_KEYS = frozenset({"v", "t", "t_browser", "tab", "frame", "kind", "url", "transition", "ref", "conn", "layer"})


def _only_keys(violations: list[str], fname: str, line_no: int, obj: dict, allowed: frozenset[str], path: str) -> None:
    """Refuse unknown fields. The names are attacker-chosen when this fires, so only the count is printed."""
    extra = [k for k in obj if k not in allowed]
    if extra:
        violations.append(f"{fname}:{line_no}: {path} unknown fields (n {len(extra)})")

# ---------------------------------------------------------------------------
# API.md §5: key allowlists
# ---------------------------------------------------------------------------

_EVENTS_KEY_ALLOWLIST: frozenset[str] = frozenset({
    "Enter", "Tab", "Escape",
    "F1", "F2", "F3", "F4", "F5", "F6", "F7", "F8", "F9", "F10", "F11", "F12",
    "Shift", "Control", "Alt", "Meta",
    "Backspace", "Delete",
    "ArrowUp", "ArrowDown", "ArrowLeft", "ArrowRight",
    "Home", "End", "PageUp", "PageDown",
})

_DOM_KEY_ALLOWLIST: frozenset[str] = frozenset({"Enter", "Tab", "Escape"})

# ---------------------------------------------------------------------------
# API.md §7: text-as-label rule sets
# ---------------------------------------------------------------------------

_TEXT_ROLES: frozenset[str] = frozenset({
    "button", "link", "tab", "checkbox", "radio", "switch", "heading", "columnheader",
})

_EDITABLE_TAGS: frozenset[str] = frozenset({
    "input", "textarea", "select", "output", "meter", "progress",
})

# ---------------------------------------------------------------------------
# Body kind allowlist
# ---------------------------------------------------------------------------

_BODY_KINDS: frozenset[str] = frozenset({
    "json", "form", "raw", "text", "skipped", "truncated", "undecodable",
})

# ---------------------------------------------------------------------------
# Pure-function belt checks (exported for test_vectors.py)
# ---------------------------------------------------------------------------

_MAX_URL_BYTES = 2048
_MAX_STRING_CODE_PTS = 80
_MAX_HEADER_NAMES = 64
_MAX_SHAPE_DEPTH = 8
_MAX_SHAPE_KEYS = 512


def is_reduced_url(s: str) -> bool:
    """Return True iff s is a fully-reduced URL (mirrors reducedURL in proto.go).

    Rules:
    - Matches the §7 reduced-URL regex (values must be "…", no fragment, no userinfo)
    - No '%' or '@' anywhere
    - Path portion contains no unreplaced opaque segment (≥4 digit run, ≥16 hex, ≥24 word)
    - Empty string is allowed for optional URL fields (e.g. el.href when absent)
    """
    if not isinstance(s, str):
        return False
    if s == "":
        return True  # optional URL field absent
    if not _REDUCED_URL_RE.match(s):
        return False
    if "%" in s or "@" in s:
        return False
    # Extract path portion (everything from first '/' after authority), without the query
    rest = s
    idx = s.find("://")
    if idx >= 0:
        rest = s[idx + 3:]
        j = rest.find("/")
        rest = rest[j:] if j >= 0 else ""
    rest = rest.split("?", 1)[0]
    return all(_reduced_segment(seg) for seg in re.split(r"[/;]", rest) if seg)


def is_reduced_token(s: str) -> bool:
    """Return True iff s is a reduced token (mirrors reducedToken in proto.go).

    Rules:
    - Empty or "{id}" → always accepted
    - No run of ≥ 4 decimal digits
    - No '%' or '@'
    - No unreplaced opaque segment when checked as a path segment
    """
    if not isinstance(s, str):
        return False
    if s == "" or s == "{id}":
        return True
    if _TOKEN_DIGIT_RE.search(s):
        return False
    if "%" in s or "@" in s:
        return False
    return _reduced_segment(s)


def is_capped_text(s: Any) -> bool:
    """Return True iff s is a valid capped-text string (mirrors boundedString/capText).

    Rules:
    - Must be a str
    - ≤ 80 Unicode code points
    - No C0/C1 control characters (category Cc)
    - No Unicode format characters (category Cf)
    """
    if not isinstance(s, str):
        return False
    if len(s) > _MAX_STRING_CODE_PTS:
        return False
    for ch in s:
        cat = unicodedata.category(ch)
        if cat in ("Cc", "Cf"):
            return False
    return True


def is_valid_skeleton(v: Any, _depth: int = 0, _count: list[int] | None = None) -> bool:
    """Return True iff v is a valid body-shape skeleton (mirrors skeletonOK in proto.go).

    Rules:
    - Strings must be type names: "string", "number", "boolean", "null", "…", "unparsable"
    - Lists must have at most one element
    - Dict keys must match the key-grammar regex
    - Depth ≤ 8, total keys ≤ 512
    """
    _TYPE_NAMES = frozenset({"string", "number", "boolean", "null", "…", "unparsable"})
    if _count is None:
        _count = [0]
    if _depth > _MAX_SHAPE_DEPTH:
        return False
    if isinstance(v, str):
        return v in _TYPE_NAMES
    if isinstance(v, list):
        if len(v) > 1:
            return False
        for item in v:
            if not is_valid_skeleton(item, _depth + 1, _count):
                return False
        return True
    if isinstance(v, dict):
        if "…" in v and v["…"] != "…":
            return False  # the marker carries the literal "…", never a nested shape
        if len(v) > _MAX_SHAPE_KEYS_PER_OBJECT + 1 or (len(v) > _MAX_SHAPE_KEYS_PER_OBJECT and "…" not in v):
            return False  # the reducer keeps 64 keys plus its "…" marker
        for k, item in v.items():
            _count[0] += 1
            if _count[0] > _MAX_SHAPE_KEYS:
                return False
            if not _KEY_GRAMMAR_RE.match(k):
                return False
            if not is_valid_skeleton(item, _depth + 1, _count):
                return False
        return True
    return False  # numbers, booleans, None, etc.


def is_valid_header_names(lst: Any) -> bool:
    """Return True iff lst is a valid header-names list (mirrors headerNames in proto.go).

    Rules:
    - Must be a list
    - Each item is a non-empty string ≤ 80 chars
    - No ':', '=', whitespace, or control/format chars
    """
    if not isinstance(lst, list):
        return False
    if len(lst) > _MAX_HEADER_NAMES:
        return False
    for item in lst:
        if not isinstance(item, str) or not item or len(item) > _MAX_STRING_CODE_PTS:
            return False
        for ch in item:
            if ch in (":", "=") or ch.isspace() or unicodedata.category(ch) in ("Cc", "Cf"):
                return False
    return True


def is_valid_body_shape(v: Any) -> bool:
    """Return True iff v is a valid body-shape object (mirrors bodyShape in proto.go).

    Rules:
    - Must be a dict with only keys {kind, shape, size, fields}
    - 'kind' must be one of the body-kind enum values
    - 'size' if present must be a number
    - 'fields' if present must be a list of key-grammar strings (≤ 64)
    - 'shape' if present must pass is_valid_skeleton
    """
    if not isinstance(v, dict):
        return False
    for k in v:
        if k not in ("kind", "shape", "size", "fields"):
            return False
    kind = v.get("kind")
    if kind not in _BODY_KINDS:
        return False
    if "size" in v and not isinstance(v["size"], (int, float)):
        return False
    if "fields" in v:
        fields = v["fields"]
        if not isinstance(fields, list) or len(fields) > _MAX_HEADER_NAMES:
            return False
        for f in fields:
            if not isinstance(f, str) or not _KEY_GRAMMAR_RE.match(f):
                return False
    if "shape" in v and not is_valid_skeleton(v["shape"]):
        return False
    return True


# ---------------------------------------------------------------------------
# Internal helpers
# ---------------------------------------------------------------------------

def _walk_strings(obj: Any, prefix: str = ""):
    """Yield (dotted-path, str-value) for every string leaf in obj."""
    if isinstance(obj, dict):
        for k, val in obj.items():
            yield from _walk_strings(val, f"{prefix}.{k}" if prefix else k)
    elif isinstance(obj, list):
        for i, val in enumerate(obj):
            yield from _walk_strings(val, f"{prefix}[{i}]")
    elif isinstance(obj, str):
        yield prefix, obj


def _add_capped_violations(
    violations: list[str], fname: str, line_no: int,
    obj: Any, skip_paths: frozenset[str] = frozenset(), prefix: str = ""
) -> None:
    """Walk obj and append capped-text violations for string leaves not in skip_paths."""
    if isinstance(obj, dict):
        for k, val in obj.items():
            path = f"{prefix}.{k}" if prefix else k
            if path in skip_paths:
                continue
            _add_capped_violations(violations, fname, line_no, val, skip_paths, path)
    elif isinstance(obj, list):
        for i, val in enumerate(obj):
            path = f"{prefix}[{i}]"
            _add_capped_violations(violations, fname, line_no, val, skip_paths, path)
    elif isinstance(obj, str):
        path = prefix
        n = len(obj)
        if n > _MAX_STRING_CODE_PTS:
            violations.append(
                f"{fname}:{line_no}: {path} exceeds 80 code points (len {n})"
            )
        else:
            for ch in obj:
                if unicodedata.category(ch) in ("Cc", "Cf"):
                    violations.append(
                        f"{fname}:{line_no}: {path} contains control/format char (len {n})"
                    )
                    break


def _check_url_field(
    violations: list[str], fname: str, line_no: int, field_path: str, val: Any,
    required: bool = False,
) -> None:
    """Check a URL-typed field; append violation if not a reduced URL."""
    if val is None:
        return
    if not isinstance(val, str):
        violations.append(f"{fname}:{line_no}: {field_path} not a string")
        return
    if not required and val == "":
        return  # optional URL absent
    byte_len = len(val.encode("utf-8", errors="replace"))
    if byte_len > _MAX_URL_BYTES:
        violations.append(
            f"{fname}:{line_no}: {field_path} not a reduced URL (len {len(val)})"
        )
        return
    if not is_reduced_url(val):
        violations.append(
            f"{fname}:{line_no}: {field_path} not a reduced URL (len {len(val)})"
        )


def _check_token_field(
    violations: list[str], fname: str, line_no: int, field_path: str, val: Any,
) -> None:
    """Check a token-typed field; append violation if not a reduced token."""
    if val is None:
        return
    if not isinstance(val, str):
        violations.append(f"{fname}:{line_no}: {field_path} not a string")
        return
    if not is_reduced_token(val):
        violations.append(
            f"{fname}:{line_no}: {field_path} not a reduced token (len {len(val)})"
        )


# ---------------------------------------------------------------------------
# Per-file belt checks
# ---------------------------------------------------------------------------

def check_events(path: Path) -> list[str]:
    """Belt-check events.jsonl. Returns list of violation messages (empty = pass)."""
    if not path.exists():
        return []
    fname = path.name
    violations: list[str] = []
    for line_no, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if not raw.strip():
            continue
        try:
            record = json.loads(raw)
        except json.JSONDecodeError as e:
            violations.append(f"{fname}:{line_no}: JSON parse error: {e}")
            continue
        if not isinstance(record, dict):
            continue

        _only_keys(violations, fname, line_no, record, _EVENTS_KEYS, "record")
        if record.get("type") in _EVENTS_VALUE_TYPES and any(k in record for k in ("text", "hash", "value")):
            violations.append(f"{fname}:{line_no}: record {record.get('type')} carries a value field")

        # key allowlist (skip `key` from the general string walk below)
        key_val = record.get("key")
        if key_val is not None:
            if not isinstance(key_val, str) or key_val not in _EVENTS_KEY_ALLOWLIST:
                violations.append(f"{fname}:{line_no}: key not in events allowlist")

        # All strings ≤ 80 code points, no control/format chars (skip already-checked key)
        _add_capped_violations(violations, fname, line_no, record, skip_paths=frozenset({"key"}))
    return violations


def check_dom(path: Path) -> list[str]:
    """Belt-check dom.jsonl. Returns list of violation messages (empty = pass)."""
    if not path.exists():
        return []
    fname = path.name
    violations: list[str] = []
    for line_no, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if not raw.strip():
            continue
        try:
            record = json.loads(raw)
        except json.JSONDecodeError as e:
            violations.append(f"{fname}:{line_no}: JSON parse error: {e}")
            continue
        if not isinstance(record, dict):
            continue

        action = record.get("action", "")

        _only_keys(violations, fname, line_no, record, _DOM_KEYS, "record")
        if isinstance(record.get("el"), dict):
            _only_keys(violations, fname, line_no, record["el"], _DOM_EL_KEYS, "el")
        if isinstance(record.get("page"), dict):
            _only_keys(violations, fname, line_no, record["page"], _DOM_PAGE_KEYS, "page")
        if "option" in record:
            violations.append(f"{fname}:{line_no}: option forbidden field")

        # key allowlist
        key_val = record.get("key")
        if key_val is not None:
            if not isinstance(key_val, str) or key_val not in _DOM_KEY_ALLOWLIST:
                violations.append(f"{fname}:{line_no}: key not in dom allowlist")

        # page.url — reduced URL
        page = record.get("page")
        if isinstance(page, dict):
            _check_url_field(violations, fname, line_no, "page.url", page.get("url"))

        # el fields
        el = record.get("el")
        if isinstance(el, dict):
            # el.href — reduced URL (optional)
            _check_url_field(violations, fname, line_no, "el.href", el.get("href"))

            # el.id — reduced token
            _check_token_field(violations, fname, line_no, "el.id", el.get("id"))

            # el.hooks.* — each value is a reduced token
            hooks = el.get("hooks")
            if isinstance(hooks, dict):
                for hk, hv in hooks.items():
                    if isinstance(hv, str):
                        _check_token_field(
                            violations, fname, line_no, f"el.hooks.{hk}", hv
                        )

            # text-as-label rule
            if "text" in el:
                tag = el.get("tag", "")
                role = el.get("role", "")
                if tag in _EDITABLE_TAGS or role not in _TEXT_ROLES or action == "type":
                    violations.append(
                        f"{fname}:{line_no}: el.text on value-bearing element"
                    )

            # sensitive rule
            if el.get("sensitive") is True:
                for k in ("text", "placeholder"):
                    if k in el:
                        violations.append(
                            f"{fname}:{line_no}: sensitive el carries {k}"
                        )
                if "value_len" in record:
                    violations.append(
                        f"{fname}:{line_no}: sensitive record carries value_len"
                    )

        # General capped-text walk — skip specially-handled fields
        _DOM_SKIP = frozenset({
            "page.url",
            "el.href",
            "el.id",
            "key",
        })
        _dom_skip_hooks_prefix = "el.hooks."

        def _dom_capped_walk(obj: Any, pfx: str) -> None:
            if isinstance(obj, dict):
                for k, val in obj.items():
                    p = f"{pfx}.{k}" if pfx else k
                    if p in _DOM_SKIP:
                        continue
                    if p.startswith(_dom_skip_hooks_prefix):
                        continue  # already checked as tokens
                    _dom_capped_walk(val, p)
            elif isinstance(obj, list):
                for i, val in enumerate(obj):
                    _dom_capped_walk(val, f"{pfx}[{i}]")
            elif isinstance(obj, str):
                n = len(obj)
                if n > _MAX_STRING_CODE_PTS:
                    violations.append(
                        f"{fname}:{line_no}: {pfx} exceeds 80 code points (len {n})"
                    )
                else:
                    for ch in obj:
                        if unicodedata.category(ch) in ("Cc", "Cf"):
                            violations.append(
                                f"{fname}:{line_no}: {pfx} contains control/format char "
                                f"(len {n})"
                            )
                            break

        _dom_capped_walk(record, "")
    return violations


def check_net(path: Path) -> list[str]:
    """Belt-check net.jsonl. Returns list of violation messages (empty = pass)."""
    if not path.exists():
        return []
    fname = path.name
    violations: list[str] = []
    for line_no, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if not raw.strip():
            continue
        try:
            record = json.loads(raw)
        except json.JSONDecodeError as e:
            violations.append(f"{fname}:{line_no}: JSON parse error: {e}")
            continue
        if not isinstance(record, dict):
            continue
        _only_keys(violations, fname, line_no, record, _NET_KEYS, "record")

        # URL fields
        _check_url_field(violations, fname, line_no, "url", record.get("url"))
        _check_url_field(violations, fname, line_no, "initiator", record.get("initiator"))

        redirects = record.get("redirects")
        if isinstance(redirects, list):
            for i, hop in enumerate(redirects):
                if isinstance(hop, dict):
                    _check_url_field(
                        violations, fname, line_no,
                        f"redirects[{i}].to", hop.get("to"),
                    )

        # Header-names fields
        for hk in ("req_headers", "resp_headers"):
            h = record.get(hk)
            if h is not None and not is_valid_header_names(h):
                violations.append(f"{fname}:{line_no}: {hk} invalid header names")

        # Body-shape fields
        for bk in ("req_body", "resp_body"):
            b = record.get(bk)
            if b is not None and not is_valid_body_shape(b):
                violations.append(f"{fname}:{line_no}: {bk} invalid body shape")

        # General capped-text walk (skip URL + structured fields)
        _NET_SKIP_TOP = frozenset({
            "url", "initiator",
            "req_headers", "resp_headers",
            "req_body", "resp_body",
        })

        def _net_capped_walk(obj: Any, pfx: str) -> None:
            if isinstance(obj, dict):
                for k, val in obj.items():
                    p = f"{pfx}.{k}" if pfx else k
                    top = p.split(".")[0].split("[")[0]
                    if top in _NET_SKIP_TOP:
                        continue
                    # Skip redirect URL values
                    if pfx.startswith("redirects[") and k == "to":
                        continue
                    _net_capped_walk(val, p)
            elif isinstance(obj, list):
                for i, val in enumerate(obj):
                    p = f"{pfx}[{i}]"
                    if pfx.startswith("redirects") and isinstance(val, dict):
                        # walk inside hop but skip 'to'
                        _net_capped_walk(val, p)
                    else:
                        _net_capped_walk(val, p)
            elif isinstance(obj, str):
                n = len(obj)
                if n > _MAX_STRING_CODE_PTS:
                    violations.append(
                        f"{fname}:{line_no}: {pfx} exceeds 80 code points (len {n})"
                    )
                else:
                    for ch in obj:
                        if unicodedata.category(ch) in ("Cc", "Cf"):
                            violations.append(
                                f"{fname}:{line_no}: {pfx} contains control/format char "
                                f"(len {n})"
                            )
                            break

        _net_capped_walk(record, "")
    return violations


def check_nav(path: Path) -> list[str]:
    """Belt-check nav.jsonl. Returns list of violation messages (empty = pass)."""
    if not path.exists():
        return []
    fname = path.name
    violations: list[str] = []
    for line_no, raw in enumerate(path.read_text(encoding="utf-8").splitlines(), 1):
        if not raw.strip():
            continue
        try:
            record = json.loads(raw)
        except json.JSONDecodeError as e:
            violations.append(f"{fname}:{line_no}: JSON parse error: {e}")
            continue
        if not isinstance(record, dict):
            continue
        _only_keys(violations, fname, line_no, record, _NAV_KEYS, "record")

        # URL field
        _check_url_field(violations, fname, line_no, "url", record.get("url"))

        # General capped-text walk (skip url)
        _add_capped_violations(
            violations, fname, line_no, record, skip_paths=frozenset({"url"})
        )
    return violations


# ---------------------------------------------------------------------------
# Top-level entry point
# ---------------------------------------------------------------------------

def run_belt_check(src: Path) -> list[str]:
    """Run belt check on all four layer files in src. Returns violations (empty = pass)."""
    return (
        check_events(src / "events.jsonl")
        + check_dom(src / "dom.jsonl")
        + check_net(src / "net.jsonl")
        + check_nav(src / "nav.jsonl")
    )
