"""vncctl — verbs: doctor, pull, token."""
from __future__ import annotations

import argparse
import base64
import hashlib
import json
import os
import re
import secrets
import stat
import sys
import tempfile
from pathlib import Path

from .errors import EXIT_OK, EXIT_USAGE, VncctlError, refused, usage
from .pull import REF_RE, SESSION_RE, pull as do_pull

_AGENT_ID_RE = re.compile(r"^[a-z0-9-]{1,64}$")
_TOKEN_LINE_RE = re.compile(r"^AOS_DESKTOP_MCP_TOKEN=")


def _out(obj: object) -> None:
    sys.stdout.write(json.dumps(obj, ensure_ascii=False) + "\n")


def _recordings_dir(a) -> Path:
    d = a.recordings_dir or os.environ.get("AOS_DESKTOP_RECORDINGS_DIR")
    if not d:
        raise usage("--recordings-dir or AOS_DESKTOP_RECORDINGS_DIR required")
    p = Path(d).expanduser().resolve()
    if not p.exists():
        raise refused(f"recordings_dir does not exist: {p}")
    if not p.is_dir():
        raise refused(f"recordings_dir is not a directory: {p}")
    # Readable check (os.access is a hint; a real permission error shows on first open)
    if not os.access(p, os.R_OK | os.X_OK):
        raise refused(f"recordings_dir is not readable: {p}")
    return p


def _find_untraversable_component(p: Path) -> str | None:
    """Walk from the root toward p and return the first component that blocks traversal."""
    parts = p.parts
    for i in range(1, len(parts) + 1):
        component = Path(*parts[:i])
        if not component.exists():
            return str(component)
        if not os.access(component, os.X_OK):
            return str(component)
    return None


def _gid_of(p: Path) -> int | None:
    try:
        return p.stat().st_gid
    except OSError:
        return None


# --- verbs -------------------------------------------------------------------

def cmd_doctor(a) -> int:
    report: dict = {"ok": False}
    recs_dir_raw = a.recordings_dir or os.environ.get("AOS_DESKTOP_RECORDINGS_DIR")
    if recs_dir_raw:
        p = Path(recs_dir_raw).expanduser().resolve()
        report["recordings_dir"] = str(p)
        perm_blocked = False
        try:
            exists = stat.S_ISDIR(p.stat().st_mode)  # is_dir() hides a permission error since 3.14
        except PermissionError:
            # A parent component blocks traversal — treat as exists=True, not readable
            exists = perm_blocked = True
        except OSError:
            exists = False
        report["recordings_dir_exists"] = exists
        if exists:
            readable = (not perm_blocked) and os.access(p, os.R_OK | os.X_OK)
            report["recordings_dir_readable"] = readable
            if not readable:
                # Diagnose which path component blocks traversal
                blocker = _find_untraversable_component(p)
                gid = _gid_of(p) if (blocker is None and not perm_blocked) else _gid_of(Path(blocker) if blocker else p.parent)
                report["recordings_dir_error"] = (
                    f"path component '{blocker or p}' is not readable/traversable "
                    f"by the current user; "
                    f"the user must be in the recordings group (gid {gid}) "
                    f"with group r-x on every parent — "
                    f"note: a Docker named-volume _data path (e.g. /var/lib/docker/volumes/*/...) "
                    f"is 0701 root and not traversable; use a host bind-mount directory instead"
                )
        else:
            report["recordings_dir_readable"] = False
    else:
        report["recordings_dir"] = None
        report["recordings_dir_exists"] = False
        report["recordings_dir_readable"] = False

    # Optional healthz probe
    port_raw = a.port or os.environ.get("AOS_DESKTOP_PORT")
    if port_raw:
        try:
            import requests  # type: ignore
            url = f"http://127.0.0.1:{port_raw}/desktop/healthz"
            r = requests.get(url, timeout=3)
            body = r.json() if r.ok else {}
            report["healthz"] = {"ok": r.ok, "status": r.status_code, "url": url}
            if "pool" in body:
                report["pool"] = body["pool"]
        except Exception as e:
            report["healthz"] = {"ok": False, "error": str(e)}

    all_ok = bool(report.get("recordings_dir_exists") and report.get("recordings_dir_readable"))
    report["ok"] = all_ok
    _out(report)
    if not all_ok:
        raise refused("recordings_dir not accessible")
    return EXIT_OK


def cmd_pull(a) -> int:
    recordings_dir = _recordings_dir(a)
    summary = do_pull(
        ref=a.ref,
        session=a.session,
        dest=Path(a.dest).expanduser().resolve(),
        recordings_dir=recordings_dir,
        include_snapshots=a.include_snapshots,
    )
    _out(summary)
    return EXIT_OK


def cmd_token(a) -> int:
    agent_id: str = a.agent_id
    env_file = Path(a.env_file).expanduser().resolve()
    rotate: bool = a.rotate

    if not _AGENT_ID_RE.match(agent_id):
        raise usage(f"agentId {agent_id!r} does not match ^[a-z0-9-]{{1,64}}$")

    # Generate the token (32 random bytes → base64url without padding)
    token_bytes = secrets.token_bytes(32)
    token = base64.urlsafe_b64encode(token_bytes).rstrip(b"=").decode("ascii")
    token_hash = hashlib.sha256(token.encode("ascii")).hexdigest()  # the recorder hashes the bearer string
    operator_line = f"{agent_id}:{token_hash}"

    if env_file.exists():
        # Check ownership and mode
        st = env_file.stat()
        if st.st_uid != os.getuid():
            raise refused(f"env-file {env_file} is not owned by the current user")
        mode = stat.S_IMODE(st.st_mode)
        # Accept 0600 or stricter (0400, 0000, etc.) — group/other bits must be 0
        if mode & 0o077:
            raise refused(
                f"env-file {env_file} has mode {oct(mode)}; "
                f"must be 0600 or stricter (no group/other read or write bits)"
            )
        existing = env_file.read_text(encoding="utf-8")
        lines = existing.splitlines(keepends=True)
        has_token_line = any(_TOKEN_LINE_RE.match(l) for l in lines)
        if has_token_line and not rotate:
            raise refused(
                f"env-file {env_file} already contains AOS_DESKTOP_MCP_TOKEN; "
                f"pass --rotate to replace it"
            )
        # Build new content: replace the token line, or append it
        new_lines = [l for l in lines if not _TOKEN_LINE_RE.match(l)]
        new_lines.append(f"AOS_DESKTOP_MCP_TOKEN={token}\n")
        new_content = "".join(new_lines)
    else:
        new_content = f"AOS_DESKTOP_MCP_TOKEN={token}\n"

    # Atomic write via temp file in same directory
    env_dir = env_file.parent
    env_dir.mkdir(parents=True, exist_ok=True)
    fd, tmp_path = tempfile.mkstemp(dir=env_dir)
    try:
        os.chmod(tmp_path, 0o600)
        with os.fdopen(fd, "w", encoding="utf-8") as fh:
            fh.write(new_content)
        os.replace(tmp_path, env_file)
    except BaseException:
        try:
            os.unlink(tmp_path)
        except OSError:
            pass
        raise

    # Print ONLY the operator line — never the token itself
    sys.stdout.write(operator_line + "\n")
    return EXIT_OK


# --- parser ------------------------------------------------------------------

def build_parser() -> argparse.ArgumentParser:
    p = argparse.ArgumentParser(prog="vncctl", description=__doc__)
    p.add_argument("--recordings-dir", help="recordings directory (env AOS_DESKTOP_RECORDINGS_DIR)")
    sub = p.add_subparsers(dest="verb", required=True)

    d = sub.add_parser("doctor", help="check recordings dir accessibility and optional healthz")
    d.add_argument("--port", help="recorder port for healthz probe (env AOS_DESKTOP_PORT; default 18090)")

    pl = sub.add_parser("pull", help="copy a §6 recording export to dest")
    pl.add_argument("ref", help="recording ref (s-[a-z2-7]{8})")
    pl.add_argument("session", help="session id (session-YYYYMMDD-HHMMSS)")
    pl.add_argument("dest", help="destination path (must not exist)")
    pl.add_argument("--include-snapshots", action="store_true",
                    help="include accessibility snapshots (no-op in v0.3; ax.jsonl not produced)")

    tk = sub.add_parser("token",
                        help="generate a bearer token for an interviewer MCP caller and write it to an env file")
    tk.add_argument("agent_id", metavar="agentId",
                    help="caller name matching ^[a-z0-9-]{1,64}$")
    tk.add_argument("--env-file", required=True, metavar="PATH",
                    help="env file to write/update (created 0600 if missing; must be 0600 and owned by current user if it exists)")
    tk.add_argument("--rotate", action="store_true",
                    help="replace existing token line (required if AOS_DESKTOP_MCP_TOKEN is already set)")

    return p


def main(argv=None) -> int:
    parser = build_parser()
    try:
        a = parser.parse_args(argv)
    except SystemExit as e:
        return EXIT_USAGE if e.code else EXIT_OK
    try:
        if a.verb == "doctor":
            return cmd_doctor(a)
        elif a.verb == "pull":
            return cmd_pull(a)
        elif a.verb == "token":
            return cmd_token(a)
        else:
            sys.stderr.write(f"vncctl: unknown verb {a.verb!r}\n")
            return EXIT_USAGE
    except VncctlError as e:
        sys.stderr.write(f"vncctl {a.verb}: {e}\n")
        return e.code


if __name__ == "__main__":
    sys.exit(main())
