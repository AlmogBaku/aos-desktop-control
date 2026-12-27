# workspace/image/Dockerfile — aos-desktop workspace appliance
#
# Build context: repo root (compose.yaml sets context: .)
# Additional build context "camoufox": ~/.cache/camoufox
#   (or bind-mount ~/.cache/camoufox:/opt/camoufox:ro at runtime;
#    in that case remove the COPY --from=camoufox lines and mount via compose)
#
# Produces a single image with:
#   - TigerVNC Xvnc (Unix-socket RFB only, no TCP listener)
#   - Openbox WM (minimal config, no terminal/launcher bindings)
#   - Camoufox + recorder XPI baked in
#   - supervisor + shim Go binaries at /opt/aos/
#
# Process model (API.md §4):
#   PID 1 / supervisor: root (caps: SETUID,SETGID,CHOWN,FOWNER,DAC_OVERRIDE,KILL)
#   Xvnc: xvnc uid 10003 (primary group aos-desktop 10010); nothing runs as 10001 (the recorder's uid)
#   openbox: browser uid 10002 (primary group browser 10002)
#   /opt/aos/supervisor: root — manages browser lifecycle (kill, wipe, respawn)
#   Camoufox + shim: browser uid 10002 / browser gid 10002
#
# Group design (API.md §4 gate requirement):
#   aos-desktop (gid 10010): xvnc's and supervisor's primary group; recorder joins via compose group_add
#   browser     (gid 10002): browser is primary member only
#   The browser uid is NOT in group aos-desktop. This is required so connecting as
#   browser to rfb.sock (0660 xvnc:aos-desktop) fails (gate 3).

# ---------------------------------------------------------------------------
# Stage 1: Build supervisor and shim Go binaries
# ---------------------------------------------------------------------------
FROM golang:1.25 AS go-build

WORKDIR /src
COPY workspace/supervisor/ .
RUN go build -o /opt/aos/supervisor ./cmd/supervisor && \
    go build -o /opt/aos/shim ./cmd/shim

# ---------------------------------------------------------------------------
# Stage 2: Runtime image
# ---------------------------------------------------------------------------
FROM debian:bookworm-slim

# System packages
# - tigervnc-standalone-server: Xvnc (no TCP VNC listener with -rfbport -1)
# - openbox: minimal window manager (browser uid, no tint2, no launchers)
# - xsel: clipboard clear at workspace reset (xsel --clear --clipboard --primary)
# - zip: build recorder.xpi from extension source
# - iproute2/procps: gate checks (ss, ps)
# - Camoufox GTK/X11/audio/GL runtime dependencies
# - fonts-dejavu-core: base font set
RUN apt-get update && apt-get install -y --no-install-recommends \
        tigervnc-standalone-server \
        openbox \
        xsel \
        xdotool \
        zip \
        ca-certificates \
        iproute2 \
        procps \
        util-linux \
        x11-utils \
        libgtk-3-0 \
        libdbus-glib-1-2 \
        libx11-xcb1 \
        libxt6 \
        libxrandr2 \
        libxdamage1 \
        libxcomposite1 \
        libxfixes3 \
        libxrender1 \
        libxcursor1 \
        libxi6 \
        libxext6 \
        libasound2 \
        libpci3 \
        libgl1 \
        fonts-dejavu-core \
    && rm -rf /var/lib/apt/lists/*

# Groups and users
# aos-desktop (gid 10010): group of the shared sockets; the recorder joins externally.
# supervisor (uid 10001): owns /run/aos/shared; NO process runs as it — 10001 is the uid the
#                         supervisor accepts as "the recorder" on workspace.sock (SO_PEERCRED), so
#                         nothing inside the workspace may hold it (D8).
# xvnc       (uid 10003): the X server. It creates rfb.sock (0660 xvnc:aos-desktop) and is an
#                         X client's attack surface; it must never pass as the recorder.
# browser    (gid 10002): primary and only group for browser; NOT in aos-desktop, so rfb.sock and
#                         workspace.sock are unreachable for it (gate 3).
RUN groupadd -g 10010 aos-desktop && \
    groupadd -g 10002 browser && \
    useradd -u 10001 -g 10010 -s /bin/sh -M -d /nonexistent supervisor && \
    useradd -u 10003 -g 10010 -s /bin/sh -M -d /nonexistent xvnc && \
    useradd -u 10002 -g 10002 -s /bin/sh -M -d /home/browser browser

# Camoufox — copied from the build context "camoufox" (compose: additional_contexts.camoufox =
# ${CAMOUFOX_DIR}, the unpacked Camoufox release for this platform).
COPY --from=camoufox / /opt/camoufox/

# Replace Camoufox shipped policies with the merged aos-desktop policy set.
# ExtensionSettings: recorder@aos-desktop.local force_installed, all others blocked.
# DisableDeveloperTools: true, DisableAppUpdate: true, ExtensionUpdate: false.
COPY workspace/policies/policies.json /opt/camoufox/distribution/policies.json

# Install autoconfig: pointer (defaults/pref/autoconfig.js) + locked-prefs (autoconfig.cfg).
# Locks: devtools.debugger.remote-enabled=false, security.sandbox.content.level=4,
#        browser.cache.disk.parent_directory, browser.shell.checkDefaultBrowser.
# xpinstall.signatures.required=false is LOCKED in autoconfig.cfg (SPIKE.md: policy alone refuses an
# unsigned XPI); safe because ExtensionSettings blocks every extension but ours.
COPY workspace/policies/defaults/pref/autoconfig.js /opt/camoufox/defaults/pref/autoconfig.js
COPY workspace/policies/autoconfig.cfg /opt/camoufox/autoconfig.cfg

# Build recorder XPI: manifest.json, redact.js, content.js, background.js, lib/
# Excludes: vendor/, test/, THIRD_PARTY.md
# Extension ID: recorder@aos-desktop.local (manifest.json browser_specific_settings.gecko.id)
RUN mkdir -p /tmp/ext-build
COPY workspace/extension/manifest.json \
     workspace/extension/redact.js \
     workspace/extension/content.js \
     workspace/extension/background.js \
     /tmp/ext-build/
COPY workspace/extension/lib/ /tmp/ext-build/lib/
RUN mkdir -p /opt/aos && \
    cd /tmp/ext-build && \
    zip -r /opt/aos/recorder.xpi manifest.json redact.js content.js background.js lib/ && \
    chmod 0644 /opt/aos/recorder.xpi && \
    rm -rf /tmp/ext-build

# Install supervisor and shim binaries (root-owned 0755, API.md §4)
COPY --from=go-build /opt/aos/supervisor /opt/aos/supervisor
COPY --from=go-build /opt/aos/shim      /opt/aos/shim
RUN chmod 0755 /opt/aos/supervisor /opt/aos/shim

# CAMOU_CONFIG fingerprint profile (vetted Windows/Win32 profile; not a secret)
COPY workspace/image/env/camou-config.json /opt/aos/camou-config.json
RUN chmod 0644 /opt/aos/camou-config.json

# Openbox configuration (minimal: no terminal/launcher bindings, no tint2)
COPY workspace/image/env/rc.xml   /etc/xdg/openbox/rc.xml
COPY workspace/image/env/menu.xml /etc/xdg/openbox/menu.xml

# Runtime directory stubs (tmpfs/volume will overlay at runtime)
RUN mkdir -p /run/aos/shared /home/browser

# Entrypoint
COPY workspace/image/entrypoint.sh /entrypoint.sh
RUN chmod 0755 /entrypoint.sh

ENTRYPOINT ["/entrypoint.sh"]
