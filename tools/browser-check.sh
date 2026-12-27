#!/usr/bin/env bash
# Live check of the agents' browsers (API.md §10), in a compose project of its own that is removed at
# the end: tools over MCP, isolation between agents, and what a browser can reach on the network.
# The workspace stack must not be running (same ports and subnets).
set -euo pipefail
cd "$(dirname "$0")/.."
TK=$(mktemp -d); DEV=$TK/devmcp; MCP=http://127.0.0.1:18091/mcp
dc() { docker compose -p aos-desktop-check "$@"; }
trap 'dc down -v --timeout 5 >/dev/null 2>&1; rm -rf "$TK"' EXIT
(cd recorder && go build -o "$DEV" ./cmd/devmcp)
export AOS_DESKTOP_MCP_CLIENTS= AOS_DESKTOP_MCP_AGENTS AOS_DESKTOP_MCP_HOSTS
AOS_DESKTOP_MCP_AGENTS="$("$DEV" token -out "$TK/a" -name agent-a),$("$DEV" token -out "$TK/b" -name agent-b)"
AOS_DESKTOP_MCP_HOSTS="$("$DEV" token -out "$TK/host" -name host)"
export AOS_DESKTOP_BROWSERS=agent-a=/var/lib/aos-desktop/browser/1,agent-b=/var/lib/aos-desktop/browser/2
export AOS_DESKTOP_PUBLIC_ORIGIN=http://127.0.0.1:18090 AOS_DESKTOP_RECORDINGS_HOST_DIR="$TK/rec"
mkdir "$TK/rec"
dc up -d --no-build egress browser-1 browser-2 recorder 2>&1 | tail -1
for _ in $(seq 30); do curl -fs http://127.0.0.1:18090/desktop/healthz && break; sleep 0.5; done; echo
call() { "$DEV" call -url "$MCP" -token-file "$TK/$1" "$2" "${3:-{\}}" 2>&1 || true; }
fail() { echo "FAIL: $*"; dc logs --tail 20 browser-1 recorder; dc exec -T browser-1 ls -lan /run/aos/shared; exit 1; }

for b in browser-1 browser-2; do for _ in $(seq 60); do dc exec -T $b test -S /run/aos/shared/browser.sock && break; sleep 0.5; done; done
echo "== a page on the internet opens"
call a browser_open '{"url":"https://example.com/"}' | tee "$TK/out"; grep -q "Example Domain" "$TK/out" || fail "no internet"
echo "== the other agent does not see it, and the host cannot act"
call b browser_read | grep "not open" || fail "agent b reached agent a's browser"
call host browser_read | grep "not allowed" || fail "the host acted"
echo "== an agent gets no ticket for the live view; the host does"
H=$(call a ask_human '{"reason":"check"}' | grep -o '[0-9a-f]\{32\}' | head -1)
call a ws_ticket "{\"handle\":\"$H\"}" | grep -i "unknown tool" || fail "the agent got a ticket"
call host ws_ticket "{\"handle\":\"$H\"}" | grep -o '"viewer":"' >/dev/null || fail "no ticket for the host"
echo "== this server, the private network and the tailnet are out of reach"
for ip in 172.30.3.1 169.254.169.254 $(ip -4 -o addr show scope global | awk '{split($4,a,"/"); print a[1]}' | sort -u | grep -v '^172\.\(1[7-9]\|2\|30\)' | head -4) ${TAILNET_PEER:-}; do
    dc exec -T browser-1 python - "$ip" <<'PY' || fail "$ip answered"
import errno, socket, sys
for port in (22, 80, 443):
    s = socket.socket(); s.settimeout(1.5)
    try:
        s.connect((sys.argv[1], port)); sys.exit(1)
    except socket.timeout: pass
    except OSError as e:
        if e.errno == errno.ECONNREFUSED: sys.exit(1)  # a refusal means the address was reached
    finally: s.close()
PY
    echo "blocked: ${ip%.*}.x"
done
echo "== the browser runs unprivileged, with Firefox's own sandbox on"
dc exec -T browser-1 sh -c 'id -u; for p in /proc/[0-9]*; do grep -qs contentproc $p/cmdline && grep -h "^Seccomp:\|^CapEff" $p/status; done | sort | uniq -c'
echo ALL PASSED
