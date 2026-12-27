# One agent's browser: Camoucat (Camoufox 159, headless) behind a small service on a Unix socket.
# The service and the browser run as uid 10020; gid 10010 (aos-desktop) lets the recorder connect.
FROM python:3.12-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends \
        libgtk-3-0 libdbus-glib-1-2 libxt6 libasound2 libx11-xcb1 libpci3 libegl1 libgl1 libgl1-mesa-dri \
        fonts-dejavu-core ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && groupadd -g 10010 aos-desktop && useradd -u 10020 -g 10010 -m -d /home/browser browser \
    && install -d -o 10020 -g 10010 -m 0700 /profile && install -d -o 10020 -g 10010 -m 0750 /run/aos/shared \
    && install -d -o 10020 -g 10010 /opt/venv
USER browser
ENV HOME=/home/browser PATH=/opt/venv/bin:$PATH PYTHONUNBUFFERED=1 PYTHONDONTWRITEBYTECODE=1 DO_NOT_TRACK=1
COPY browser/requirements.txt /tmp/requirements.txt
# The venv belongs to the browser user: `camoucat fetch` installs its fingerprint model inside it.
RUN python -m venv /opt/venv && pip install -q --no-cache-dir -r /tmp/requirements.txt && python -m camoucat fetch
# The root file system is read-only; the font set belongs to the saved identity, so it lives beside it.
RUN rm -rf ~/.cache/camoucat/fontconfig && ln -s /profile/fontconfig ~/.cache/camoucat/fontconfig
COPY browser/service.py /opt/service.py
CMD ["python", "/opt/service.py"]
