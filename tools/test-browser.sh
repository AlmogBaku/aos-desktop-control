#!/usr/bin/env bash
# The browser service's tests, inside its image and under the same hardening as compose.yaml.
set -euo pipefail
cd "$(dirname "$0")/.."
docker build -q -f browser/Dockerfile -t aos-desktop-browser:dev . >/dev/null
exec docker run --rm --init --cap-drop ALL --security-opt no-new-privileges:true --security-opt seccomp=workspace/seccomp.json \
    --read-only --tmpfs /tmp:mode=01777 --tmpfs /profile:uid=10020,gid=10010,mode=0700 --shm-size 512m --memory 3g \
    -v "$PWD/browser:/t:ro" -w /tmp -e PYTHONPATH=/t aos-desktop-browser:dev python /t/test_service.py
