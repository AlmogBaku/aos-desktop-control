#!/bin/bash
# workspace/image/entrypoint.sh — aos-desktop workspace appliance entrypoint
#
# Runs as root inside a capability-bounded container.
# Caps available: SETUID, SETGID, CHOWN, FOWNER, DAC_OVERRIDE, KILL
# Security: no-new-privileges, seccomp=workspace/seccomp.json, read_only rootfs
#
# Brings up: Xvnc (xvnc uid), supervisor (root; it starts openbox as the browser uid).
# Does NOT start Camoufox — the supervisor manages the browser lifecycle.
#
# Group layout (API.md §4, gate 3):
#   aos-desktop (gid 10010): group of the shared sockets; recorder joins externally.
#   xvnc        (uid 10003): the X server; never the recorder's uid 10001 (SO_PEERCRED on workspace.sock).
#   browser     (gid 10002): browser's primary group only; NOT in aos-desktop.
#   rfb.sock is 0660 xvnc:aos-desktop   — browser (not in 10010) CANNOT connect.
#   shim.sock is 0660 root:browser      — browser (gid 10002) CAN connect.
#
# /run/aos permission: 0751 (owner rwx, group r-x, others --x).
#   supervisor and aos-desktop members can enter fully.
#   browser ("other") has only --x = can traverse to shim.sock by full path.
#   browser cannot LIST /run/aos, cannot enter /run/aos/shared (0770).
#
# Rule: do ALL chmod BEFORE chown (SPIKE finding: chown before chmod loses access).
set -e

SUPERVISOR_UID=10001
SUPERVISOR_GID=10010   # aos-desktop
BROWSER_UID=10002
BROWSER_GID=10002      # browser group (NOT aos-desktop)

# ---------------------------------------------------------------------------
# 1. /run/aos (tmpfs): 0751 supervisor:aos-desktop
#    0751: supervisor full rwx; aos-desktop group r-x; others --x
#    --x on "others" lets the browser process traverse /run/aos/ to reach
#    shim.sock by full path, without being able to list the directory.
# ---------------------------------------------------------------------------
chmod 0751 /run/aos
chown ${SUPERVISOR_UID}:${SUPERVISOR_GID} /run/aos

# ---------------------------------------------------------------------------
# 2. /run/aos/shared (named volume): 0770 supervisor:aos-desktop
#    Browser (not in aos-desktop) has "other" = --- → cannot enter → cannot
#    connect to rfb.sock or workspace.sock (gate 3).
# ---------------------------------------------------------------------------
chmod 0770 /run/aos/shared
chown ${SUPERVISOR_UID}:${SUPERVISOR_GID} /run/aos/shared

# ---------------------------------------------------------------------------
# 3. /home/browser (tmpfs): 0700 browser:browser
#    The native-messaging manifest bind is mounted inside this tmpfs at:
#    /home/browser/.camoufox/native-messaging-hosts/ (read-only).
#    Docker creates the mount point before the entrypoint runs.
#    KeepPaths in BrowserCtl preserves .camoufox/ across resets.
# ---------------------------------------------------------------------------
chmod 0700 /home/browser
chown ${BROWSER_UID}:${BROWSER_GID} /home/browser

# /tmp and /dev/shm are tmpfs with mode=01777 set by compose.

# ---------------------------------------------------------------------------
# 4. Xvnc as its own uid (10003:10010 = xvnc:aos-desktop). Never the recorder's uid (10001):
#    the supervisor accepts that uid on workspace.sock, and Xvnc is reachable by the browser.
# ---------------------------------------------------------------------------
XVNC_UID=${XVNC_UID:-10003}
if [ "${XVNC_UID}" = "${RECORDER_UID:-10001}" ] || [ "${XVNC_UID}" = "${BROWSER_UID}" ]; then
    echo "[entrypoint] refusing: XVNC_UID must differ from the recorder uid and the browser uid (D8)" >&2
    exit 1
fi
echo "[entrypoint] Starting Xvnc :1 (rfb.sock → /run/aos/shared/rfb.sock)"
setpriv --reuid=${XVNC_UID} --regid=${SUPERVISOR_GID} --init-groups -- \
    Xvnc :1 \
        -geometry 1366x768 \
        -depth 24 \
        -rfbunixpath /run/aos/shared/rfb.sock \
        -rfbport -1 \
        -SecurityTypes None \
        -localhost yes \
    &

for i in $(seq 1 30); do
    setpriv --reuid=${XVNC_UID} --regid=${SUPERVISOR_GID} --init-groups -- \
        env DISPLAY=:1 xdpyinfo >/dev/null 2>&1 && \
        { echo "[entrypoint] Xvnc ready (try $i)"; break; }
    sleep 0.5
done

# Fix rfb.sock: Xvnc creates it 0600; spec requires 0660 xvnc:aos-desktop so the recorder
# (gid 10010) connects and the browser (not in the group) cannot.
if [ -S /run/aos/shared/rfb.sock ]; then
    chown ${XVNC_UID}:${SUPERVISOR_GID} /run/aos/shared/rfb.sock
    chmod 0660 /run/aos/shared/rfb.sock
fi

# ---------------------------------------------------------------------------
# 5. openbox: started and owned by the supervisor (fresh instance after every reset).

# ---------------------------------------------------------------------------
# 6. Supervisor (root — kills/wipes browser uid state at reset)
#    --browser-gid 10002: shim.sock gets gid 10002 (browser can connect).
#    --recorder-uid 10001: the recorder image runs as uid 10001 (SO_PEERCRED on workspace.sock).
# ---------------------------------------------------------------------------
echo "[entrypoint] Starting supervisor (root)"
exec /opt/aos/supervisor \
    --shared         /run/aos/shared \
    --shim-sock      /run/aos/shim.sock \
    --browser-uid    ${BROWSER_UID} \
    --browser-gid    ${BROWSER_GID} \
    --browser-home   /home/browser \
    --camoufox       /opt/camoufox/camoufox \
    --display        :1 \
    --config         /opt/aos/camou-config.json \
    --start-url      "${AOS_START_URL:-}" \
    --recorder-uid   ${RECORDER_UID:-10001}
