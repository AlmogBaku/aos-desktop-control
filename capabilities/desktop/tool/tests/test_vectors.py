"""Vector-file gate: every reduced-shape output accepted, every unreduced input rejected.

Loads the repository's vectors/redact.json, which the extension and the server test too,
and for each vector whose fn has a belt counterpart:
  - out value must be ACCEPTED by the matching belt check function
  - in value (when it differs from out) must be REJECTED

Fns without a belt counterpart — skipped with explicit reason:
  - isSensitiveKey: no belt counterpart; its effect is omitted fields,
    verified by the sensitive:true rule (tested in test_pull.py)
"""
from __future__ import annotations

import json
from pathlib import Path

import pytest

from aos_desktopctl.belt import (
    is_capped_text,
    is_reduced_token,
    is_reduced_url,
    is_valid_body_shape,
    is_valid_header_names,
    is_valid_skeleton,
)

_VECTORS_PATH = Path(__file__).parents[4] / "vectors/redact.json"

# Fns that have a belt check function
_FN_TO_CHECK = {
    "reduceUrl": is_reduced_url,
    "reduceToken": is_reduced_token,
    "capText": is_capped_text,
    "skeleton": is_valid_skeleton,
    "headerNames": is_valid_header_names,
    "reduceFormData": is_valid_body_shape,
}

# Fns explicitly skipped and why
_SKIP_FNS: dict[str, str] = {
    "isSensitiveKey": (
        "no belt counterpart: its effect is omitted fields, "
        "verified by the sensitive:true rule"
    ),
}


def _load_vectors() -> list[dict]:
    data = json.loads(_VECTORS_PATH.read_text(encoding="utf-8"))
    assert data.get("schema_version") == 1
    assert isinstance(data.get("vectors"), list)
    return data["vectors"]


def _make_params():
    """Build parametrize list: (fn, in_val, out_val) for all testable fns."""
    params = []
    for v in _load_vectors():
        fn = v["fn"]
        if fn in _SKIP_FNS:
            continue
        if fn not in _FN_TO_CHECK:
            # Unknown fn — skip with warning (future-proof)
            continue
        params.append(pytest.param(fn, v["in"], v["out"], id=f"{fn}:{v['in']!r:.40}"))
    return params


@pytest.mark.parametrize("fn,in_val,out_val", _make_params())
def test_vector_out_accepted(fn, in_val, out_val):
    """Every reduced output must be ACCEPTED by the belt check."""
    check = _FN_TO_CHECK[fn]
    assert check(out_val), (
        f"belt.{check.__name__}({out_val!r}) returned False — "
        f"reduced output must be accepted"
    )


@pytest.mark.parametrize("fn,in_val,out_val", _make_params())
def test_vector_in_rejected_when_different(fn, in_val, out_val):
    """Every unreduced input (when it differs from output) must be REJECTED."""
    if in_val == out_val:
        pytest.skip("in == out; no rejection to verify")
    check = _FN_TO_CHECK[fn]
    assert not check(in_val), (
        f"belt.{check.__name__}({in_val!r:.60}) returned True — "
        f"unreduced input must be rejected"
    )


def test_skipped_fns_are_documented():
    """All fns in the vector file are either mapped or explicitly skipped."""
    fns_in_file = {v["fn"] for v in _load_vectors()}
    unmapped = fns_in_file - set(_FN_TO_CHECK) - set(_SKIP_FNS)
    assert not unmapped, f"Vector fns without a mapping or skip entry: {unmapped}"


def test_skip_reasons_non_empty():
    """Each skip entry has a non-empty reason string."""
    for fn, reason in _SKIP_FNS.items():
        assert reason, f"Empty skip reason for {fn!r}"


def test_key_cap_boundary_invariants():
    from aos_desktopctl.belt import is_valid_skeleton
    big = {f"k{i}": "string" for i in range(64)}
    assert is_valid_skeleton({**big, "…": "…"})
    assert not is_valid_skeleton({**big, "k64": "string"})            # 65 keys without the marker
    assert not is_valid_skeleton({**big, "k64": "string", "…": "…"})  # 66 entries
    assert not is_valid_skeleton({**big, "…": {"x": "string"}})       # the marker is not a slot
