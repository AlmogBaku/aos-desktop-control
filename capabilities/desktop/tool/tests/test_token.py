"""Tests for desktopctl token: creation, rotation, mode checks, hash verification."""
from __future__ import annotations

import hashlib
import os
import re
import stat
from pathlib import Path

import pytest

from conftest import run_capturing

AGENT = "my-interviewer"
BAD_AGENTS = [
    "UPPER",            # uppercase not allowed
    "has space",        # space
    "a" * 65,           # too long
    "",                 # empty
    "has/slash",        # slash
]
TOKEN_LINE_RE = re.compile(r"^AOS_DESKTOP_MCP_TOKEN=([A-Za-z0-9_-]+)$", re.MULTILINE)
HASH_LINE_RE = re.compile(r"^([a-z0-9-]{1,64}):([0-9a-f]{64})$")


def _read_token(env_file: Path) -> str | None:
    m = TOKEN_LINE_RE.search(env_file.read_text(encoding="utf-8"))
    return m.group(1) if m else None


def _sha256_of_token(token: str) -> str:
    """The recorder hashes the bearer string as sent (callers.go)."""
    return hashlib.sha256(token.encode("ascii")).hexdigest()


# ---------------------------------------------------------------------------
# Basic creation
# ---------------------------------------------------------------------------

def test_token_creates_new_file(tmp_path, capsys):
    env_file = tmp_path / ".env"
    code, out, err = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code == 0, err
    # File created with 0600
    assert env_file.exists()
    assert stat.S_IMODE(env_file.stat().st_mode) == 0o600
    token = _read_token(env_file)
    assert token is not None


def test_token_stdout_is_hash_line_only(tmp_path, capsys):
    env_file = tmp_path / ".env"
    code, out, err = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code == 0, err
    # stdout must be exactly <agentId>:<sha256hex>
    lines = out.strip().splitlines()
    assert len(lines) == 1, f"expected 1 line on stdout, got: {out!r}"
    m = HASH_LINE_RE.match(lines[0])
    assert m, f"stdout {lines[0]!r} does not match <agentId>:<sha256hex>"
    assert m.group(1) == AGENT


def test_token_hash_equals_sha256_of_written_token(tmp_path, capsys):
    env_file = tmp_path / ".env"
    code, out, err = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code == 0, err
    token = _read_token(env_file)
    assert token is not None
    expected_hash = _sha256_of_token(token)
    m = HASH_LINE_RE.match(out.strip())
    assert m, f"stdout not a hash line: {out!r}"
    assert m.group(2) == expected_hash, "hash on stdout does not match SHA-256 of written token"


def test_token_never_in_stdout(tmp_path, capsys):
    env_file = tmp_path / ".env"
    code, out, err = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code == 0, err
    token = _read_token(env_file)
    assert token is not None
    assert token not in out, "token must not appear in stdout"
    assert token not in err, "token must not appear in stderr"


# ---------------------------------------------------------------------------
# Existing file: preserve other lines
# ---------------------------------------------------------------------------

def test_token_preserves_other_lines(tmp_path, capsys):
    env_file = tmp_path / ".env"
    env_file.write_text("SOME_VAR=hello\nOTHER=world\n", encoding="utf-8")
    env_file.chmod(0o600)
    code, out, err = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code == 0, err
    content = env_file.read_text(encoding="utf-8")
    assert "SOME_VAR=hello" in content
    assert "OTHER=world" in content
    assert TOKEN_LINE_RE.search(content)


# ---------------------------------------------------------------------------
# Refuse without --rotate when token line exists
# ---------------------------------------------------------------------------

def test_token_refuses_without_rotate(tmp_path, capsys):
    env_file = tmp_path / ".env"
    # First creation
    code, out, err = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code == 0
    first_token = _read_token(env_file)
    # Second without --rotate
    code2, out2, err2 = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code2 != 0, "should fail without --rotate when token already exists"
    # Token must not change
    assert _read_token(env_file) == first_token


def test_token_rotate_replaces(tmp_path, capsys):
    env_file = tmp_path / ".env"
    code, out, _ = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code == 0
    first_token = _read_token(env_file)
    code2, out2, err2 = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file),
                                      "--rotate")
    assert code2 == 0, err2
    second_token = _read_token(env_file)
    assert second_token is not None
    # After rotation the file has exactly one token line
    content = env_file.read_text(encoding="utf-8")
    assert content.count("AOS_DESKTOP_MCP_TOKEN=") == 1
    # Hash line matches new token
    m = HASH_LINE_RE.match(out2.strip())
    assert m
    assert m.group(2) == _sha256_of_token(second_token)


# ---------------------------------------------------------------------------
# Bad agentId
# ---------------------------------------------------------------------------

@pytest.mark.parametrize("bad_id", BAD_AGENTS)
def test_token_bad_agent_id(tmp_path, capsys, bad_id):
    env_file = tmp_path / ".env"
    code, out, err = run_capturing(capsys, "token", bad_id, "--env-file", str(env_file))
    assert code != 0, f"expected failure for agentId {bad_id!r}"
    assert not env_file.exists(), "env file must not be created on bad agentId"


# ---------------------------------------------------------------------------
# Bad file mode refused
# ---------------------------------------------------------------------------

def test_token_refuses_bad_mode(tmp_path, capsys):
    env_file = tmp_path / ".env"
    env_file.write_text("X=1\n", encoding="utf-8")
    env_file.chmod(0o644)  # group/other readable — not strict enough
    code, out, err = run_capturing(capsys, "token", AGENT, "--env-file", str(env_file))
    assert code != 0, "should refuse env-file with mode 0644"
    # Token must not be written
    content = env_file.read_text(encoding="utf-8")
    assert "AOS_DESKTOP_MCP_TOKEN=" not in content
