#!/usr/bin/env bash
# Dev round trip (R1 gate, API.md): bring up fixture + workspaces + recorder with per-run MCP tokens,
# open a desktop over MCP, record a keyboard-driven interaction with the SYNTHETIC fixture page over a
# real RFB session through the live tool, stop, and print what landed on disk.
# Never points at anything but the fixture. Tokens live in a 0700 temp dir; only hashes reach the env.
set -euo pipefail
cd "$(dirname "$0")/.."
DEV=/tmp/devmcp; TK=$(mktemp -d /tmp/aos-devmcp.XXXXXX); chmod 700 "$TK"; trap 'rm -rf "$TK"' EXIT
BASE=http://127.0.0.1:18090; MCP=http://127.0.0.1:18091/mcp
(cd recorder && go build -o "$DEV" ./cmd/devmcp)
export AOS_DESKTOP_MCP_CLIENTS="$("$DEV" token -out "$TK/a" -name rt-interviewer-a),$("$DEV" token -out "$TK/b" -name rt-interviewer-b),$("$DEV" token -out "$TK/c" -name rt-interviewer-c)"
export AOS_DESKTOP_MCP_HOSTS="$("$DEV" token -out "$TK/host" -name rt-host)"
RP=$(mktemp -d /tmp/aos-devrec.XXXXXX); REC="$RP/rec"; mkdir "$REC"; export AOS_DESKTOP_RECORDINGS_HOST_DIR="$REC"  # per-run host dir, owned as in prod
docker run --rm -v "$REC":/r busybox sh -c 'chown 10001:10010 /r && chmod 2750 /r'
trap 'rm -rf "$TK"; docker run --rm -v "$REC":/r busybox sh -c "rm -rf /r/*"; rm -rf "$RP"' EXIT
docker compose up -d --force-recreate egress fixture && docker compose up -d --force-recreate workspace-1 workspace-2 && sleep 6 && docker compose up -d --force-recreate recorder # fresh workspaces (a broken one needs a container restart), egress rules first, then the recorder primes (resets) every workspace at boot
for i in $(seq 1 30); do curl -fsS "$BASE/desktop/healthz" >/dev/null 2>&1 && break; sleep 1; done
echo "== healthz"; curl -fsS "$BASE/desktop/healthz"; echo
echo "== workspace: listeners, processes, extension"
docker compose exec -T workspace-1 sh -c 'ss -ltn | tail -n +2; ps -o user,pid,cmd ax | grep -E "Xvnc|openbox|camoufox|supervisor" | grep -v grep | cut -c1-110; sleep 8; grep -o "\"id\":\"recorder@aos-desktop.local\"[^}]*\"active\":[a-z]*" /home/browser/profile/extensions.json | head -1; grep -o "recorder@aos-desktop.local[^}]*signedState\":[0-9]*" /home/browser/profile/extensions.json | grep -o "signedState\":[0-9]*" | head -1'
dm() { local who=$1; shift; "$DEV" "$1" -url "$MCP" -token-file "$TK/$who" "${@:2}"; }
json() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p"; }
echo "== MCP auth: no token / wrong token → 404 like an unknown path; the health listener serves no MCP"
for h in "" "Authorization: Bearer wrong"; do curl -s -o /dev/null -w "%{http_code} " -X POST ${h:+-H "$h"} -H 'Content-Type: application/json' -d '{}' "$MCP"; done
curl -s -o /dev/null -w "%{http_code} (health listener /mcp)\n" -X POST "$BASE/mcp"
echo "== tools/list (open_desktop model-visible, the rest app-only)"; dm host list | tr ',' '\n' | grep -o '"name":"[a-z_]*"\|"visibility":\[[^]]*\]' | paste - -
echo "== console resource"; dm host read
echo "== open_desktop (interviewer A, ref A) twice → same handle; host token refused"
HA=$(dm a call open_desktop '{"ref":"s-aaaa2222"}' | json handle)
[ "$(dm a call open_desktop '{"ref":"s-aaaa2222"}' | json handle)" = "$HA" ] && echo "same handle" || { echo "HANDLE CHANGED"; exit 1; }
dm host call open_desktop '{"ref":"s-aaaa2222"}' && { echo "HOST OPENED A DESKTOP"; exit 1; } || echo "host open_desktop refused"
echo "== lease: hold a live stream so Camoufox starts and its shim connects (guest sees the desktop first)"
dm host drive -handle "$HA" -hold 14s
for i in $(seq 1 60); do docker compose exec -T workspace-1 pgrep -f /opt/aos/shim >/dev/null 2>&1 && { echo "shim up after ${i}s"; break; }; sleep 1; done
echo "== record_start"; dm host call record_start "{\"handle\":\"$HA\"}"
echo "== drive (Tab, type Ada, Tab, Tab, Return → Save fires the XHR)"; dm host drive -handle "$HA"
echo "== record_stop"; SESSION=$(dm host call record_stop "{\"handle\":\"$HA\"}" | json session); echo "$SESSION"
echo "== on disk (recordings host dir)"
docker run --rm -v "$REC":/r:ro busybox sh -c "ls -la /r/s-aaaa2222/$SESSION; echo; echo '-- meta'; cat /r/s-aaaa2222/$SESSION/meta.json; echo; echo '-- events'; cat /r/s-aaaa2222/$SESSION/events.jsonl; echo '-- dom'; cat /r/s-aaaa2222/$SESSION/dom.jsonl; echo '-- net'; cat /r/s-aaaa2222/$SESSION/net.jsonl; echo '-- steps'; cat /r/s-aaaa2222/$SESSION/steps.jsonl; echo '-- timeline'; cat /r/s-aaaa2222/$SESSION/timeline.md"
echo "== value-leak grep (must print nothing)"
docker run --rm -v "$REC":/r:ro busybox sh -c "grep -rn 'Ada\|value\"' /r/s-aaaa2222/$SESSION/ || true"

echo "== exclusivity (M3): B leases workspace-2; C finds the pool full; B moving to a new ref frees only B's own lease; B cannot use A's handle"
HB=$(dm b call open_desktop '{"ref":"s-bbbb3333"}' | json handle); dm host drive -handle "$HB" -hold 6s
echo "-- healthz after B"; curl -fsS "$BASE/desktop/healthz"; echo
dm c call open_desktop '{"ref":"s-dddd5555"}' && { echo "POOL NOT FULL"; exit 1; } || echo "C refused: pool full"
HB2=$(dm b call open_desktop '{"ref":"s-cccc4444"}' | json handle); [ -n "$HB2" ] && [ "$HB2" != "$HB" ] && echo "B moved to a new ref (own lease freed)"
dm host call status "{\"handle\":\"$HA\"}" >/dev/null && echo "A's lease intact" || { echo "A's LEASE TAKEN"; exit 1; }
dm b call status "{\"handle\":\"$HA\"}" && { echo "B USED A's HANDLE"; exit 1; } || echo "B refused A's handle"
echo "-- a live stream opens only with its own handle, and never for an interviewer"
C=$(dm host call live "{\"handle\":\"$HA\"}" | json conn); [ -n "$C" ] || { echo "NO STREAM"; exit 1; }
dm host call live "{\"handle\":\"$HB2\",\"conn\":\"$C\"}" | grep -q '"closed":1006' && echo "B's handle does not reach A's stream" || { echo "STREAM CROSSED"; exit 1; }
dm a call live "{\"handle\":\"$HA\"}" && { echo "INTERVIEWER GOT THE LIVE VIEW"; exit 1; } || echo "interviewer refused"
echo "== egress (D7/D9): from the workspace, the gateway and the metadata address are unreachable (REJECT → errno 113, or timeout), the fixture answers; DOCKER-USER carries the aos-desktop rules"
sudo -n iptables -S AOS-DESKTOP-FWD; sudo -n iptables -S AOS-DESKTOP-IN; [ "$({ sudo -n iptables -S DOCKER-USER; sudo -n iptables -S INPUT; } | grep -c "j AOS-DESKTOP")" = 2 ] && echo "two jumps (INPUT, DOCKER-USER)" || { echo "JUMPS MISSING"; exit 1; }
{ sudo -n iptables -S AOS-DESKTOP-FWD; sudo -n iptables -S AOS-DESKTOP-IN; } | grep -q DROP && { echo "STALE DROP RULES"; exit 1; }
# per source subnet, every ACCEPT must precede that subnet's reject-all ($4 is the -s CIDR)
sudo -n iptables -S AOS-DESKTOP-FWD | grep -v '^-N' | awk '{src=$4} /ACCEPT/{if (r[src]) bad=1} /REJECT/{if (!r[src]) r[src]=NR} END{exit (bad || length(r)==0)}' && echo "allows precede each reject-all" || { echo "RULE ORDER WRONG"; exit 1; }
{ sudo -n iptables -S AOS-DESKTOP-FWD; sudo -n iptables -S AOS-DESKTOP-IN; } | sort | uniq -d | grep -q . && { echo "DUPLICATE RULES"; exit 1; } || echo "no duplicate rules"
docker compose exec -T workspace-1 sh -c '[ "$(cat /proc/sys/net/ipv6/conf/all/disable_ipv6)$(cat /proc/sys/net/ipv6/conf/eth0/disable_ipv6)" = 11 ] && echo "ipv6 disabled (all/eth0): 1 1" || { echo "IPV6 ENABLED"; exit 1; }' 
docker compose exec -T workspace-1 python3 -c '
import socket
gw = [l.split()[2] for l in open("/proc/net/route") if l.split()[1] == "00000000"][0]
gw = ".".join(str(int(gw[i:i+2], 16)) for i in (6, 4, 2, 0))
for name, addr in (("gateway", (gw, 80)), ("metadata", ("169.254.169.254", 80)), ("fixture", ("fixture", 8088))):
    s = socket.socket(); s.settimeout(2)
    try:
        s.connect(addr); print(name, "CONNECTED")
    except socket.timeout:
        print(name, "timeout (dropped)")
    except OSError as e:
        print(name, type(e).__name__, e.errno)
    finally:
        s.close()'
echo "-- sustained: a tight connect loop at the gateway across more than one apply cycle (40 s) must never connect (no fail-open window during rebuilds)"
docker compose exec -T workspace-1 python3 -c '
import socket, time
gw = [l.split()[2] for l in open("/proc/net/route") if l.split()[1] == "00000000"][0]
gw = ".".join(str(int(gw[i:i+2], 16)) for i in (6, 4, 2, 0))
end = time.time() + 40; n = ok = answered = 0
while time.time() < end:
    s = socket.socket(); s.settimeout(0.05); n += 1
    try:
        s.connect((gw, 80)); ok += 1
    except ConnectionRefusedError:
        answered += 1  # the host answered: the filter was not in force for that packet
    except OSError:
        pass  # EHOSTUNREACH / timeout: rejected by the filter
    finally:
        s.close()
print("attempts", n, "connected", ok, "answered_by_host", answered)
raise SystemExit(1 if (ok or answered) else 0)' || { echo "FAIL-OPEN WINDOW OBSERVED"; exit 1; }
echo "-- repair: remove the DOCKER-USER jump and one AOS-DESKTOP-IN rule by hand; both must be back within one 5 s cycle"
sudo -n iptables -D DOCKER-USER -j AOS-DESKTOP-FWD && sudo -n iptables -D AOS-DESKTOP-IN 1
sleep 7
[ "$(sudo -n iptables -S DOCKER-USER | grep -c 'j AOS-DESKTOP-FWD')" = 1 ] && [ "$(sudo -n iptables -S AOS-DESKTOP-IN | grep -c '^-A')" = 4 ] && echo "jump and rule repaired within one cycle" || { echo "REPAIR FAILED"; sudo -n iptables -S AOS-DESKTOP-IN; exit 1; }
docker compose logs --no-log-prefix egress 2>&1 | grep -c "re-attached\|rules applied"
echo "-- displacement: a foreign rule inserted at INPUT 1 must be pushed below our jump within one cycle, leaving exactly one jump"
sudo -n iptables -I INPUT -j RETURN -m comment --comment "rt-displacement-probe"
sleep 7
[ "$(sudo -n iptables -S INPUT 1)" = "-A INPUT -j AOS-DESKTOP-IN" ] && [ "$(sudo -n iptables -S INPUT | grep -c 'j AOS-DESKTOP-IN')" = 1 ] && echo "INPUT jump back at rule 1, single" || { echo "INPUT JUMP NOT RESTORED"; sudo -n iptables -S INPUT | head -4; exit 1; }
sudo -n iptables -D INPUT -j RETURN -m comment --comment "rt-displacement-probe"
echo "-- from workspace-2: the fixture on its own network answers, the gateway does not"
docker compose exec -T workspace-2 python3 -c '
import socket
for name, addr in (("fixture", ("172.30.2.10", 8088)), ("gateway", ("172.30.2.1", 80))):
    s = socket.socket(); s.settimeout(2)
    try:
        s.connect(addr); print(name, "CONNECTED")
    except socket.timeout: print(name, "timeout")
    except OSError as e: print(name, type(e).__name__, e.errno)
    finally: s.close()'
echo "== identity boundary (D8): the browser uid cannot connect to rfb.sock / workspace.sock (expect two PermissionErrors); the shim socket is reachable; the xvnc uid reaches workspace.sock but is not the recorder (connection closed by peer)"
docker compose exec -T workspace-1 setpriv --reuid=10003 --regid=10010 --clear-groups python3 -c '
import socket
s = socket.socket(socket.AF_UNIX); s.settimeout(3)
try:
    s.connect("/run/aos/shared/workspace.sock"); s.sendall(b"{\"cmd\":\"status\"}\n")
    d = s.recv(4096); print("xvnc uid on workspace.sock:", "REFUSED (closed)" if not d else "ANSWERED " + d.decode().strip())
except (BrokenPipeError, ConnectionResetError) as e:
    print("xvnc uid on workspace.sock: REFUSED (peer closed on credentials:", type(e).__name__ + ")")
except OSError as e:
    print("xvnc uid on workspace.sock: refused", type(e).__name__)'
docker compose exec -T workspace-1 sh -c 'ps -o user= ax | sort | uniq -c | grep -w "supervisor" && echo "PROCESS RUNS AS 10001 — MUST NOT" || echo "no process runs as uid 10001"' 
docker compose exec -T workspace-1 setpriv --reuid=10002 --regid=10002 --clear-groups python3 -c '
import socket
for p in ("/run/aos/shared/rfb.sock", "/run/aos/shared/workspace.sock", "/run/aos/shim.sock"):
    s = socket.socket(socket.AF_UNIX)
    try:
        s.connect(p); print(p, "CONNECTED")
    except OSError as e:
        print(p, type(e).__name__, e.errno)
    finally:
        s.close()'
echo "== sandbox (D4): every Camoufox content process runs under a seccomp filter (Seccomp: 2) and no browser-owned process is uid 0"
docker compose exec -T workspace-1 sh -c 'for p in $(pgrep -f contentproc); do grep -H "^Seccomp:" /proc/$p/status; done | sort | uniq -c; ps -o user= -o cmd= ax | grep -i camoufox | grep -v "grep\|/opt/aos/supervisor" | awk "{print \$1}" | sort | uniq -c'
