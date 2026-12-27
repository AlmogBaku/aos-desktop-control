"""Shared test fixtures for aos-desktopctl tests."""
from __future__ import annotations

import json
from pathlib import Path

import pytest

from aos_desktopctl.cli import main


def run(*argv: str, env_overrides: dict | None = None, monkeypatch=None):
    """Run the CLI and return (exit_code,)."""
    code = main(list(argv))
    return code


def run_capturing(capsys, *argv: str):
    """Run the CLI and return (exit_code, stdout, stderr)."""
    code = main(list(argv))
    cap = capsys.readouterr()
    return code, cap.out, cap.err


# minimal recording layout
VALID_META = {
    "schema_version": 1,
    "session": "session-20260922-120000",
    "ref": "s-aa2bb3cc",
    "agentId": "guest-interviewer",
    "started_at": "2026-09-22T12:00:00Z",
    "ended_at": "2026-09-22T12:05:00Z",
    "geometry": [1366, 768],
    "clock_offset_ms": 0,
    "layers": ["input", "dom", "net", "nav"],
    "caps_hit": [],
}


def make_recording(root: Path, ref: str, session: str, meta: dict | None = None,
                   events_lines: list[str] | None = None,
                   dom_lines: list[str] | None = None) -> Path:
    """Create a minimal recording directory. Returns the session path."""
    src = root / ref / session
    src.mkdir(parents=True)
    m = dict(VALID_META)
    m["ref"] = ref
    m["session"] = session
    if meta:
        m.update(meta)
    (src / "meta.json").write_text(json.dumps(m), encoding="utf-8")
    (src / "timeline.md").write_text(f"# Recording {session}\n", encoding="utf-8")
    (src / "steps.jsonl").write_text("", encoding="utf-8")
    (src / "events.jsonl").write_text(
        "\n".join(events_lines or []) + ("\n" if events_lines else ""),
        encoding="utf-8"
    )
    (src / "dom.jsonl").write_text(
        "\n".join(dom_lines or []) + ("\n" if dom_lines else ""),
        encoding="utf-8"
    )
    (src / "net.jsonl").write_text("", encoding="utf-8")
    (src / "nav.jsonl").write_text("", encoding="utf-8")
    frames = src / "frames"
    frames.mkdir()
    (frames / "00000.png").write_bytes(b"\x89PNG")
    return src
