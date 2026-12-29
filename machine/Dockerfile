# One machine: a browser, and when a person needs to see it, a screen with sound (Selkies).
# MACHINE_MODE picks headless or screen; everything runs as uid 10020. The root file system is
# read-only at run time and nothing here outlives the container.
FROM python:3.12-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends \
        libgtk-3-0 libdbus-glib-1-2 libxt6 libasound2 libpulse0 libx11-xcb1 libpci3 libegl1 libgl1 libgl1-mesa-dri libavcodec59 \
        x11-xserver-utils xsettingsd fonts-dejavu-core fonts-noto-core ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && useradd -u 10020 -m -d /home/browser browser && install -d -o 10020 /opt/venv
USER browser
ENV HOME=/home/browser PATH=/opt/venv/bin:$PATH PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1 DO_NOT_TRACK=1
COPY machine/requirements.txt machine/selkies.txt /tmp/
# The venv belongs to the browser user: `camoucat fetch` installs its fingerprint model inside it.
# The identity is always Linux, so the fonts only macOS or Windows identities use are left out.
RUN python -m venv /opt/venv && pip install -q --no-cache-dir -r /tmp/requirements.txt \
    && pip install -q --no-cache-dir --no-deps --require-hashes -r /tmp/selkies.txt \
    && python -m camoucat fetch \
    && cd ~/.cache/camoucat/browsers/official/*/fonts && rm -rf M W MW \
    && rm -rf ~/.cache/camoucat/fontconfig && ln -s /tmp/home/fontconfig ~/.cache/camoucat/fontconfig
COPY machine/windows.xml /etc/xdg/openbox/rc.xml
COPY machine/extension/aos_desktop_recorder.json /usr/lib/mozilla/native-messaging-hosts/
COPY machine/extension/manifest.json machine/extension/*.js /opt/recorder/
COPY machine/extension/lib /opt/recorder/lib
COPY machine/service.py machine/forward.py /opt/
EXPOSE 8080 8081
CMD ["python", "/opt/service.py"]
