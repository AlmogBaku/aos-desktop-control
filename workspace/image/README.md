# workspace/image — aos-desktop workspace appliance

A single-container VNC desktop that the recorder dials for per-session leases.
Each container instance is one isolated workspace; two run in parallel by default.

## Process table

| Process | UID | Notes |
|---|---|---|
| `/entrypoint.sh` (PID 1) | root | Sets up tmpfs ownership, starts Xvnc, then `exec supervisor` (which starts openbox as the browser uid) |
| `Xvnc :1` | 10003 (xvnc) | RFB on `/run/aos/shared/rfb.sock` only — **no TCP listener** |
| `openbox` | 10002 (browser) | Minimal WM; no terminal/launcher bindings |
| `/opt/aos/supervisor` | root | Manages browser lifecycle: lease, record start/stop, reset/wipe, respawn |
| `camoufox` + subprocs | 10002 (browser) | Spawned by supervisor via setresuid; profile per lease |
| `/opt/aos/shim` | 10002 (browser) | Spawned by Camoufox via native messaging; bridges extension → shim.sock |

The only long-running root process is `/opt/aos/supervisor`.

## Socket layout

```
/run/aos/                tmpfs 0751 supervisor:aos-desktop
  shim.sock              created by supervisor, 0660 root:browser
                         browser dials this; SO_PEERCRED uid must be 10002
/run/aos/shared/         named volume 0770 supervisor:aos-desktop
  workspace.sock         supervisor listens; recorder dials; SO_PEERCRED uid = recorder uid
  rfb.sock               Xvnc -rfbunixpath; 0660 xvnc:aos-desktop;
                         recorder proxies RFB bytes; browser uid CANNOT connect (gate 3)
```

## Seccomp profile (`workspace/seccomp.json`)

Base: moby default (`https://raw.githubusercontent.com/moby/moby/v28.0.4/profiles/seccomp/default.json`).

Additions vs. base:
1. Removed `{names:[clone3], action:SCMP_ACT_ERRNO, errnoRet:38, excludes:{caps:[CAP_SYS_ADMIN]}}` — this blocked `clone3` for containers without SYS_ADMIN.
2. Added `{names:[clone,clone3,unshare], action:SCMP_ACT_ALLOW}` — Firefox user-namespace process sandbox requires these with CLONE_NEWUSER.
3. Added `{names:[chroot], action:SCMP_ACT_ALLOW}` — Firefox content processes call `chroot` inside their user namespace (where they have effective root). The container has no `CAP_SYS_CHROOT` and Firefox's own seccomp filter is the inner constraint.

## Capability justification

| Cap | Why |
|---|---|
| SETUID, SETGID | supervisor setresuid/setresgid to browser uid (10002) when spawning Camoufox |
| CHOWN | entrypoint chowns `/run/aos`, `/run/aos/shared`, `/home/browser` |
| FOWNER | entrypoint chmod on dirs after chown |
| DAC_OVERRIDE | supervisor kills and wipes browser-uid files, deletes profile dir at reset |
| KILL | supervisor kills Camoufox and shim processes at reset |

## Security gates

1. `ss -ltn` → Docker DNS resolver on 127.0.0.11 only (no application TCP listeners; Xvnc is Unix-socket-only with `-rfbport -1`)
2. `ps` → Xvnc as xvnc (10003), openbox + camoufox as browser, only `/opt/aos/supervisor` as root; nothing as 10001
3. `/proc/<content-pid>/status Seccomp: 2` → Firefox BPF filter active (confirmed all content processes)
4. `extensions.json` → `signedState: 0` with the extension enabled (the signature pref is locked off in autoconfig.cfg; SPIKE.md)
5. `find / -xdev -user browser` → `/home/browser` only; `-xdev` excludes tmpfs mounts at `/home/browser`, `/tmp`, `/dev/shm`, and `/run/aos`, so browser-owned files in those tmpfs are not listed (intentional — the check proves no browser files on the root FS overlay)
6. Connecting as browser uid to `rfb.sock` → permission denied (browser gid=10002, socket gid=10010, browser NOT in aos-desktop)

## Egress filter

Applied by the `egress` compose service (`workspace/egress/apply.sh`): chains `AOS-DESKTOP-FWD` (from `DOCKER-USER`) and `AOS-DESKTOP-IN` (from `INPUT`), REJECT with `icmp-host-unreachable`. The supervisor verifies the effect at every reset (`egress_denied`). Do not run iptables inside the workspace container.
