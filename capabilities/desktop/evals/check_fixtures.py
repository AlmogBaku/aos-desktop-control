#!/usr/bin/env python3
"""desktop fixtures: tool pytest + vncctl pull happy path and refusals against a synthetic recording.

Builds a fake §6 recording dir from fixtures and verifies:
  - pull happy path copies the §6 layout
  - pull refusals (bad ref, bad session, existing dest, schema_version mismatch,
    agentId mismatch)
  - belt-check refusals (value field, long string, disallowed key, option field)
"""
from __future__ import annotations

import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

HERE = Path(__file__).resolve().parent
TOOL = HERE.parent / "tool"
FIXTURES = HERE / "fixtures"

AGENT = "guest-interviewer-eval"
REF = "s-ev4ltest"
SESSION = "session-20260922-100000"

# §6 layout files expected after a successful pull
LAYOUT_FILES = [
    "timeline.md", "steps.jsonl", "events.jsonl", "dom.jsonl",
    "net.jsonl", "nav.jsonl", "meta.json",
]
LAYOUT_DIRS = ["frames"]


def tool_cmd(*args: str) -> list[str]:
    if shutil.which("uv"):
        return ["uv", "run", "--project", str(TOOL), *args]
    return [sys.executable, "-m", "aos_vncctl.cli", *args[1:]]


def run_pytest() -> dict:
    r = subprocess.run(tool_cmd("pytest", "-q"), cwd=TOOL, text=True, capture_output=True)
    tail = (r.stdout + r.stderr).strip().splitlines()[-3:]
    return {"ok": r.returncode == 0, "tail": tail}


def make_recording(root: Path, ref: str, session: str, meta_override: dict | None = None,
                   events_lines: list[str] | None = None,
                   dom_lines: list[str] | None = None) -> Path:
    src = root / ref / session
    src.mkdir(parents=True, exist_ok=True)
    meta = {
        "schema_version": 1,
        "session": session,
        "ref": ref,
        "agentId": AGENT,
        "started_at": "2026-09-22T10:00:00Z",
        "ended_at": "2026-09-22T10:05:00Z",
        "geometry": [1366, 768],
        "clock_offset_ms": 0,
        "layers": ["input", "dom", "net", "nav"],
        "caps_hit": [],
    }
    if meta_override:
        meta.update(meta_override)
    (src / "meta.json").write_text(json.dumps(meta), encoding="utf-8")
    (src / "timeline.md").write_text(f"# Recording {session}\n\n- geometry: 1366x768\n", encoding="utf-8")
    (src / "steps.jsonl").write_text(json.dumps({"v": 1, "i": 0, "t": 500, "action": "click", "dom": None, "net": [], "frames": {}, "narration": []}) + "\n", encoding="utf-8")
    (src / "events.jsonl").write_text("\n".join(events_lines or []) + ("\n" if events_lines else ""), encoding="utf-8")
    (src / "dom.jsonl").write_text("\n".join(dom_lines or []) + ("\n" if dom_lines else ""), encoding="utf-8")
    (src / "net.jsonl").write_text("", encoding="utf-8")
    (src / "nav.jsonl").write_text("", encoding="utf-8")
    frames = src / "frames"
    frames.mkdir(exist_ok=True)
    (frames / "00000.png").write_bytes(b"\x89PNG")
    (frames / "00001.png").write_bytes(b"\x89PNG")
    return src


def run_pull(recs: Path, ref: str, session: str, dest: Path,
             extra_args: list[str] | None = None,
             env_override: dict | None = None) -> tuple[int, str, str]:
    env = {**os.environ, "GUEST_INTERVIEWER_AGENT": AGENT}
    if env_override:
        env.update(env_override)
    cmd = tool_cmd("vncctl", "--recordings-dir", str(recs), "pull", ref, session, str(dest))
    if extra_args:
        cmd.extend(extra_args)
    r = subprocess.run(cmd, text=True, capture_output=True, env=env)
    return r.returncode, r.stdout.strip(), r.stderr.strip()


def check_happy_path(recs: Path, tmp: Path) -> list[str]:
    dest = tmp / "happy-out"
    code, out, err = run_pull(recs, REF, SESSION, dest)
    problems = []
    if code != 0:
        return [f"happy path: exit {code}: {err}"]
    for f in LAYOUT_FILES:
        if not (dest / f).exists():
            problems.append(f"happy path: missing {f}")
    for d in LAYOUT_DIRS:
        if not (dest / d).is_dir():
            problems.append(f"happy path: missing dir {d}/")
    # frames should be present
    if not list((dest / "frames").iterdir()):
        problems.append("happy path: frames/ is empty")
    try:
        summary = json.loads(out)
        if summary.get("ref") != REF:
            problems.append(f"happy path: summary ref={summary.get('ref')!r}")
        if summary.get("session") != SESSION:
            problems.append(f"happy path: summary session={summary.get('session')!r}")
    except (json.JSONDecodeError, AttributeError) as e:
        problems.append(f"happy path: bad summary JSON: {e}")
    return problems


def check_refusals(recs: Path, tmp: Path) -> list[str]:
    problems = []

    # Bad ref
    code, _, err = run_pull(recs, "bad-ref", SESSION, tmp / "r1")
    if code != 2:
        problems.append(f"bad ref: expected exit 2, got {code}")

    # Bad session
    code, _, err = run_pull(recs, REF, "bad-session", tmp / "r2")
    if code != 2:
        problems.append(f"bad session: expected exit 2, got {code}")

    # Existing dest
    exist = tmp / "r3"
    exist.mkdir()
    code, _, err = run_pull(recs, REF, SESSION, exist)
    if code != 3:
        problems.append(f"existing dest: expected exit 3, got {code}")

    # Missing GUEST_INTERVIEWER_AGENT
    dest4 = tmp / "r4"
    env = {**os.environ}
    env.pop("GUEST_INTERVIEWER_AGENT", None)
    cmd = tool_cmd("vncctl", "--recordings-dir", str(recs), "pull", REF, SESSION, str(dest4))
    r = subprocess.run(cmd, text=True, capture_output=True, env=env)
    if r.returncode != 3:
        problems.append(f"missing agent env: expected exit 3, got {r.returncode}")

    # Wrong schema_version
    bad_recs = tmp / "bad-schema"
    make_recording(bad_recs, REF, SESSION, meta_override={"schema_version": 2})
    code, _, err = run_pull(bad_recs, REF, SESSION, tmp / "r5")
    if code != 3:
        problems.append(f"schema_version=2: expected exit 3, got {code}")

    # Wrong agentId
    other_recs = tmp / "bad-agent"
    make_recording(other_recs, REF, SESSION, meta_override={"agentId": "other"})
    code, _, err = run_pull(other_recs, REF, SESSION, tmp / "r6")
    if code != 3:
        problems.append(f"wrong agentId: expected exit 3, got {code}")

    return problems


def check_belt_refusals(tmp: Path) -> list[str]:
    problems = []

    # value in events
    br = tmp / "belt-value-events"
    make_recording(br, REF, SESSION,
                   events_lines=[json.dumps({"v": 1, "t": 0, "type": "click", "value": "leak"})])
    code, _, err = run_pull(br, REF, SESSION, tmp / "bv1")
    if code != 3:
        problems.append(f"value in events: expected exit 3, got {code}")

    # value in dom
    br2 = tmp / "belt-value-dom"
    make_recording(br2, REF, SESSION,
                   dom_lines=[json.dumps({"v": 1, "t": 0, "action": "type", "value": "secret"})])
    code, _, err = run_pull(br2, REF, SESSION, tmp / "bv2")
    if code != 3:
        problems.append(f"value in dom: expected exit 3, got {code}")

    # long string
    br3 = tmp / "belt-long-str"
    make_recording(br3, REF, SESSION,
                   events_lines=[json.dumps({"v": 1, "t": 0, "type": "screenshot", "frame": "x" * 81})])
    code, _, err = run_pull(br3, REF, SESSION, tmp / "bv3")
    if code != 3:
        problems.append(f"long string: expected exit 3, got {code}")

    # disallowed key in events
    br4 = tmp / "belt-key-events"
    make_recording(br4, REF, SESSION,
                   events_lines=[json.dumps({"v": 1, "t": 0, "type": "key", "key": "a"})])
    code, _, err = run_pull(br4, REF, SESSION, tmp / "bv4")
    if code != 3:
        problems.append(f"disallowed key in events: expected exit 3, got {code}")

    # disallowed key in dom (F5 not in dom allowlist)
    br5 = tmp / "belt-key-dom"
    make_recording(br5, REF, SESSION,
                   dom_lines=[json.dumps({"v": 1, "t": 0, "action": "key", "key": "F5"})])
    code, _, err = run_pull(br5, REF, SESSION, tmp / "bv5")
    if code != 3:
        problems.append(f"disallowed key in dom: expected exit 3, got {code}")

    # option field in dom
    br6 = tmp / "belt-option-dom"
    make_recording(br6, REF, SESSION,
                   dom_lines=[json.dumps({"v": 1, "t": 0, "action": "select", "option": "leaked"})])
    code, _, err = run_pull(br6, REF, SESSION, tmp / "bv6")
    if code != 3:
        problems.append(f"option in dom: expected exit 3, got {code}")

    return problems


def main(argv: list[str]) -> int:
    report: dict = {}
    report["pytest"] = run_pytest()

    with tempfile.TemporaryDirectory(prefix="desktop-evals-") as tmp_str:
        tmp = Path(tmp_str)
        recs = tmp / "recordings"
        make_recording(recs, REF, SESSION)

        report["happy_path"] = {"problems": check_happy_path(recs, tmp)}
        report["happy_path"]["ok"] = not report["happy_path"]["problems"]

        report["refusals"] = {"problems": check_refusals(recs, tmp)}
        report["refusals"]["ok"] = not report["refusals"]["problems"]

        report["belt_refusals"] = {"problems": check_belt_refusals(tmp)}
        report["belt_refusals"]["ok"] = not report["belt_refusals"]["problems"]

    ok = all(
        report[k].get("ok", False)
        for k in ("pytest", "happy_path", "refusals", "belt_refusals")
    )
    report["ok"] = ok
    print(json.dumps(report, indent=2, ensure_ascii=False))
    return 0 if ok else 1


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
