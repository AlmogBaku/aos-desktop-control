"""Tests for vncctl pull: regex pins, refusals, layout copy, belt check."""
from __future__ import annotations

import json
import re
from pathlib import Path

import pytest

from aos_vncctl.pull import REF_RE, SESSION_RE
from conftest import make_recording, run_capturing

AGENT = "guest-interviewer"
REF = "s-aa2bb3cc"
SESSION = "session-20260922-120000"


# ---------------------------------------------------------------------------
# Regex pins
# ---------------------------------------------------------------------------

@pytest.mark.parametrize("ref", [
    "s-aa2bb3cc",
    "s-22222222",
    "s-abcdefab",
    "s-234abcde",
])
def test_ref_regex_valid(ref):
    assert REF_RE.match(ref)


@pytest.mark.parametrize("ref", [
    "s-AAAAAAAA",   # uppercase not allowed (a-z2-7 only)
    "s-1234567",    # 7 chars instead of 8
    "s-123456789",  # 9 chars
    "aa2bb3cc",     # missing s- prefix
    "s-aa2bb3c!",   # bad char
    "",
])
def test_ref_regex_invalid(ref):
    assert not REF_RE.match(ref)


@pytest.mark.parametrize("session", [
    "session-20260922-120000",
    "session-19991231-235959",
])
def test_session_regex_valid(session):
    assert SESSION_RE.match(session)


@pytest.mark.parametrize("session", [
    "session-2026922-120000",   # date 7 digits
    "session-20260922-12000",   # time 5 digits
    "session-20260922120000",   # missing hyphen
    "20260922-120000",          # missing session- prefix
    "",
])
def test_session_regex_invalid(session):
    assert not SESSION_RE.match(session)


# ---------------------------------------------------------------------------
# Happy path: layout copy
# ---------------------------------------------------------------------------

def test_pull_happy_path(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    make_recording(recs, REF, SESSION)
    dest = tmp_path / "out"
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(dest))
    assert code == 0, err
    # §6 layout files present
    for f in ("timeline.md", "steps.jsonl", "events.jsonl", "dom.jsonl",
              "net.jsonl", "nav.jsonl", "meta.json"):
        assert (dest / f).exists(), f"missing {f}"
    assert (dest / "frames").is_dir()
    assert (dest / "frames" / "00000.png").exists()
    summary = json.loads(out)
    assert summary["ref"] == REF
    assert summary["session"] == SESSION


def test_pull_include_snapshots_noop(tmp_path, monkeypatch, capsys):
    """--include-snapshots is a no-op in v0.3 (no ax.jsonl produced)."""
    recs = tmp_path / "recordings"
    make_recording(recs, REF, SESSION)
    dest = tmp_path / "out"
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(dest),
                                   "--include-snapshots")
    assert code == 0, err
    summary = json.loads(out)
    assert summary["include_snapshots_noop"] is True
    assert not (dest / "ax.jsonl").exists()


# ---------------------------------------------------------------------------
# Refusals
# ---------------------------------------------------------------------------

def test_pull_refuses_bad_ref(tmp_path, monkeypatch, capsys):
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(tmp_path),
                                   "pull", "bad-ref", SESSION, str(tmp_path / "o"))
    assert code == 2, err  # usage


def test_pull_refuses_bad_session(tmp_path, monkeypatch, capsys):
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(tmp_path),
                                   "pull", REF, "bad-session", str(tmp_path / "o"))
    assert code == 2, err  # usage


def test_pull_refuses_existing_dest(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    make_recording(recs, REF, SESSION)
    dest = tmp_path / "out"
    dest.mkdir()
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(dest))
    assert code == 3, err  # refused


def test_pull_refuses_missing_meta(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    src = recs / REF / SESSION
    src.mkdir(parents=True)
    # No meta.json
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3, err  # refused: meta.json missing


def test_pull_refuses_wrong_schema_version(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    make_recording(recs, REF, SESSION, meta={"schema_version": 2})
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3, err


def test_pull_refuses_wrong_agent_id(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    make_recording(recs, REF, SESSION, meta={"agentId": "other-agent"})
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3, err


def test_pull_refuses_missing_guest_agent_env(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    make_recording(recs, REF, SESSION)
    monkeypatch.delenv("GUEST_INTERVIEWER_AGENT", raising=False)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3, err


# ---------------------------------------------------------------------------
# Belt check refusals
# ---------------------------------------------------------------------------

def test_pull_refuses_value_in_events(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    bad_event = json.dumps({"v": 1, "t": 0, "type": "click", "value": "leaked"})
    make_recording(recs, REF, SESSION, events_lines=[bad_event])
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3
    assert "unknown fields" in err


def test_pull_refuses_value_in_dom(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    bad_dom = json.dumps({"v": 1, "t": 0, "action": "type", "value": "secret"})
    make_recording(recs, REF, SESSION, dom_lines=[bad_dom])
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3
    assert "unknown fields" in err


def test_pull_refuses_long_string_in_events(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    long_str = "x" * 81
    bad_event = json.dumps({"v": 1, "t": 0, "type": "screenshot", "frame": long_str})
    make_recording(recs, REF, SESSION, events_lines=[bad_event])
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3
    assert "81" in err or "80" in err


def test_pull_refuses_disallowed_key_in_events(tmp_path, monkeypatch, capsys):
    """A key value not in the events allowlist should fail belt check."""
    recs = tmp_path / "recordings"
    # "a" is a printable keysym that should never appear as key (only in typed.len)
    bad_event = json.dumps({"v": 1, "t": 0, "type": "key", "key": "a"})
    make_recording(recs, REF, SESSION, events_lines=[bad_event])
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3
    assert "allowlist" in err or "key" in err


def test_pull_refuses_disallowed_key_in_dom(tmp_path, monkeypatch, capsys):
    """A dom key value not in {Enter, Tab, Escape} should fail belt check."""
    recs = tmp_path / "recordings"
    # "F5" is allowed in events but NOT in dom
    bad_dom = json.dumps({"v": 1, "t": 0, "action": "key", "key": "F5"})
    make_recording(recs, REF, SESSION, dom_lines=[bad_dom])
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3
    assert "allowlist" in err or "key" in err


def test_pull_refuses_option_field_in_dom(tmp_path, monkeypatch, capsys):
    """A dom record with an 'option' field should fail belt check."""
    recs = tmp_path / "recordings"
    bad_dom = json.dumps({"v": 1, "t": 0, "action": "select",
                          "option": "leaked-option-label"})
    make_recording(recs, REF, SESSION, dom_lines=[bad_dom])
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 3
    assert "option" in err


def test_belt_check_passes_allowed_events_keys(tmp_path, monkeypatch, capsys):
    """All allowed key values in events.jsonl should pass the belt check."""
    from aos_vncctl.belt import _EVENTS_KEY_ALLOWLIST
    recs = tmp_path / "recordings"
    events_lines = [
        json.dumps({"v": 1, "t": i * 100, "type": "key", "key": k})
        for i, k in enumerate(sorted(_EVENTS_KEY_ALLOWLIST))
    ]
    make_recording(recs, REF, SESSION, events_lines=events_lines)
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 0, err


def test_belt_check_passes_allowed_dom_keys(tmp_path, monkeypatch, capsys):
    """All allowed key values in dom.jsonl should pass the belt check."""
    recs = tmp_path / "recordings"
    dom_lines = [
        json.dumps({"v": 1, "t": i * 100, "action": "key", "key": k})
        for i, k in enumerate(["Enter", "Tab", "Escape"])
    ]
    make_recording(recs, REF, SESSION, dom_lines=dom_lines)
    monkeypatch.setenv("GUEST_INTERVIEWER_AGENT", AGENT)
    code, out, err = run_capturing(capsys, "--recordings-dir", str(recs),
                                   "pull", REF, SESSION, str(tmp_path / "o"))
    assert code == 0, err

