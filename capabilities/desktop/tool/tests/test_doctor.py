"""Tests for desktopctl doctor."""
from __future__ import annotations

import json
import os
import stat

import pytest

from conftest import run_capturing


def test_doctor_ok(tmp_path, monkeypatch, capsys):
    recs = tmp_path / "recordings"
    recs.mkdir()
    monkeypatch.setenv("AOS_DESKTOP_RECORDINGS_DIR", str(recs))
    code, out, err = run_capturing(capsys, "doctor")
    assert code == 0, err
    report = json.loads(out)
    assert report["ok"] is True
    assert report["recordings_dir_exists"] is True
    assert report["recordings_dir_readable"] is True


def test_doctor_missing_dir(tmp_path, monkeypatch, capsys):
    monkeypatch.setenv("AOS_DESKTOP_RECORDINGS_DIR", str(tmp_path / "nope"))
    code, out, err = run_capturing(capsys, "doctor")
    assert code == 3
    report = json.loads(out)
    assert report["ok"] is False
    assert report["recordings_dir_exists"] is False


def test_doctor_no_recordings_dir_configured(monkeypatch, capsys):
    monkeypatch.delenv("AOS_DESKTOP_RECORDINGS_DIR", raising=False)
    code, out, err = run_capturing(capsys, "doctor")
    # Should still output JSON and report ok: False
    report = json.loads(out)
    assert report["ok"] is False
    assert report["recordings_dir"] is None


@pytest.mark.skipif(os.getuid() == 0, reason="root bypasses permission checks")
def test_doctor_non_traversable_dir_reports_path_and_group(tmp_path, monkeypatch, capsys):
    """When recordings dir is not traversable, error message names the blocking component
    and mentions the recordings group."""
    parent = tmp_path / "blocked"
    parent.mkdir(mode=0o700)
    recs = parent / "recordings"
    recs.mkdir(mode=0o750)
    # Remove execute bit from parent so the child is unreachable
    parent.chmod(0o000)
    try:
        monkeypatch.setenv("AOS_DESKTOP_RECORDINGS_DIR", str(recs))
        code, out, err = run_capturing(capsys, "doctor")
        assert code == 3
        report = json.loads(out)
        assert report["ok"] is False
        assert report["recordings_dir_readable"] is False
        # Error message must mention the blocking path and the group concept
        error_msg = report.get("recordings_dir_error", "")
        assert error_msg, "expected recordings_dir_error in report"
        assert "group" in error_msg.lower(), f"error should mention group: {error_msg!r}"
        assert "bind-mount" in error_msg.lower() or "host" in error_msg.lower(), (
            f"error should mention Docker bind-mount alternative: {error_msg!r}"
        )
    finally:
        parent.chmod(0o700)  # restore so tmp_path cleanup works
