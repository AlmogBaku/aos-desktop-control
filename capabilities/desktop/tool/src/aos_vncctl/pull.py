"""vncctl pull — copy a §6 recording export from recordings_dir to dest."""
from __future__ import annotations

import json
import os
import re
import shutil
from pathlib import Path

from .belt import run_belt_check
from .errors import refused, usage

# API.md §5 ref/session regexes
REF_RE = re.compile(r"^s-[a-z2-7]{8}$")
SESSION_RE = re.compile(r"^session-\d{8}-\d{6}$")

# §6 layout: files and directories to copy
_FILES = [
    "timeline.md",
    "steps.jsonl",
    "events.jsonl",
    "dom.jsonl",
    "net.jsonl",
    "nav.jsonl",
    "meta.json",
]
_DIRS = ["frames"]


def pull(ref: str, session: str, dest: Path, recordings_dir: Path,
         include_snapshots: bool = False) -> dict:
    """Copy a §6 recording export to dest, running all refusal checks first.

    include_snapshots is accepted but is a no-op in v0.3 (ax.jsonl is not produced).
    Returns a summary dict.
    """
    # Regex validation
    if not REF_RE.match(ref):
        raise usage(f"ref {ref!r} does not match s-[a-z2-7]{{8}}")
    if not SESSION_RE.match(session):
        raise usage(f"session {session!r} does not match session-YYYYMMDD-HHMMSS")

    # Dest must not exist
    if dest.exists():
        raise refused(f"dest already exists: {dest}")

    # Locate source
    src = recordings_dir / ref / session
    if not src.is_dir():
        raise usage(f"recording not found: {src}")

    # meta.json checks
    meta_path = src / "meta.json"
    if not meta_path.exists():
        raise refused(f"meta.json missing in {src}")
    try:
        meta = json.loads(meta_path.read_text(encoding="utf-8"))
    except (json.JSONDecodeError, OSError) as e:
        raise refused(f"meta.json unreadable: {e}")

    if meta.get("schema_version") != 1:
        raise refused(
            f"schema_version {meta.get('schema_version')!r} != 1"
        )

    agent_id = os.environ.get("GUEST_INTERVIEWER_AGENT")
    if not agent_id:
        raise refused("GUEST_INTERVIEWER_AGENT env var is required")
    if meta.get("agentId") != agent_id:
        raise refused(
            f"meta.agentId {meta.get('agentId')!r} != GUEST_INTERVIEWER_AGENT {agent_id!r}"
        )

    # Belt check (before writing anything)
    violations = run_belt_check(src)
    if violations:
        msg = "belt check failed:\n" + "\n".join(f"  {v}" for v in violations)
        raise refused(msg)

    # Copy §6 layout
    dest.mkdir(parents=True)
    copied_files: list[str] = []
    missing_files: list[str] = []

    for fname in _FILES:
        fp = src / fname
        if fp.exists():
            shutil.copy2(fp, dest / fname)
            copied_files.append(fname)
        else:
            missing_files.append(fname)

    for dname in _DIRS:
        dp = src / dname
        if dp.is_dir():
            shutil.copytree(dp, dest / dname)
            copied_files.append(dname + "/")
        else:
            missing_files.append(dname + "/")

    return {
        "ref": ref,
        "session": session,
        "dest": str(dest),
        "copied": copied_files,
        "missing": missing_files,
        "include_snapshots_noop": include_snapshots,
    }
