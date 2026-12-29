#!/usr/bin/env bash
# The page helper's tests, inside the machine image and as locked down as a real machine.
set -euo pipefail
cd "$(dirname "$0")/.."
image=${1:-aos-desktop-control-machine:latest}
exec docker run --rm --init --cap-drop ALL --security-opt no-new-privileges:true \
    --security-opt seccomp=server/internal/machine/seccomp.json --read-only --tmpfs /tmp:mode=01777 --shm-size 1g --memory 3g \
    -v "$PWD/machine/test_service.py:/t/test_service.py:ro" -w /tmp -e PYTHONPATH=/opt "$image" python /t/test_service.py "${@:2}"
