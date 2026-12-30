#!/usr/bin/env bash
# Checks a running server with real containers: who may do what, logins, the limit, the network, and
# closing. It takes about three minutes. One host has one server, so the installed one stops for
# that time (its open browsers close, their names stay) and starts again at the end.
# It needs both images (docker compose build server machine) and the internet.
set -euo pipefail
cd "$(dirname "$0")/.."
T=$(mktemp -d)
finish() {
    stop
    rm -rf "$T"
    [ -z "$was" ] || docker compose start server >/dev/null 2>&1
}
stop() { docker stop -t 45 aos-desktop-control-check >/dev/null 2>&1 || true; wait; }
was=$(docker compose ps -q --status running server)
trap finish EXIT
(cd server && go build -o "$T/" ./cmd/devmcp)
[ -z "$was" ] || docker compose stop server >/dev/null 2>&1

key() { "$T/devmcp" token -out "$T/$1" -name "$1"; }
mkdir "$T/rec" "$T/state" "$T/console" && echo page >"$T/console/index.html"
export AOS_DESKTOP_PORT=18290 AOS_DESKTOP_MCP_PORT=18291 AOS_DESKTOP_PUBLIC_URL=http://127.0.0.1:18290
export AOS_DESKTOP_RECORDINGS_DIR=$T/rec AOS_DESKTOP_STATE_DIR=$T/state AOS_DESKTOP_CONSOLE_DIR=$T/console
export AOS_DESKTOP_MAX_MACHINES=3 AOS_DESKTOP_IDLE_TIMEOUT=1m AOS_DESKTOP_MCP_AGENTS AOS_DESKTOP_MCP_HOSTS
AOS_DESKTOP_MCP_AGENTS="$(key a),$(key b)" AOS_DESKTOP_MCP_HOSTS="$(key host)"
start() {
    docker run --rm --name aos-desktop-control-check --network host --user "$(id -u):$(id -g)" \
        --group-add "$(stat -c %g /var/run/docker.sock)" --read-only --cap-drop ALL --cap-add NET_ADMIN \
        -v /var/run/docker.sock:/var/run/docker.sock -v "$T:$T" --env-file <(env | grep ^AOS_DESKTOP_) \
        aos-desktop-control:latest >>"$T/log" 2>&1 &
    for _ in $(seq 40); do curl -fs "$AOS_DESKTOP_PUBLIC_URL/healthz" >/dev/null && return; sleep 0.25; done
    cat "$T/log"; exit 1
}
call() { "$T/devmcp" call -url http://127.0.0.1:18291/mcp -token-file "$T/$1" "$2" "$3" 2>&1 || true; }
machines() { docker ps -q --filter label=com.aos-desktop-control.machine | wc -l; }
ok() { # what, the pattern that shows it, the answer
    if grep -qiE -- "$2" <<<"$3"; then echo "ok    $1"; else echo "FAIL  $1"; echo "$3" | head -20; exit 1; fi
}
name() { grep -oE 'm-[0-9a-f]{8}' <<<"$1" | head -1; }
ref() { grep -E "$1" <<<"$2" | grep -oE 'ref=(f[0-9]+)?e[0-9]+' | head -1 | cut -d= -f2; }
handle() { grep -oE '"handle":"[0-9a-f]{32}' | head -1 | cut -d'"' -f4; }
site=https://the-internet.herokuapp.com

start
ok "nothing runs before the first call" '^0$' "$(machines)"

echo "== logins"
out=$(call a browser_open "{\"url\":\"$site/login\",\"logins\":\"demo\"}"); A=$(name "$out")
page=$(call a browser_read "{\"name\":\"$A\"}")
call a browser_type "{\"name\":\"$A\",\"ref\":\"$(ref 'textbox.*Username' "$page")\",\"text\":\"tomsmith\"}" >/dev/null
out=$(call a browser_type "{\"name\":\"$A\",\"ref\":\"$(ref 'textbox.*Password' "$page")\",\"text\":\"SuperSecretPassword!\",\"submit\":true}")
sleep 1
ok "logged in without a screen" 'secure area' "$(call a browser_read "{\"name\":\"$A\"}")"
H=$(call a ask_human "{\"name\":\"$A\",\"reason\":\"check\"}" | handle)
ok "still logged in on the screen" 'secure area' "$(call a browser_read "{\"name\":\"$A\"}")"
out=$(call a browser_open "{\"url\":\"$site/secure\"}"); N=$(name "$out")
ok "no logins name: not logged in" 'login page' "$(call a browser_read "{\"name\":\"$N\"}")"
page=$(call a browser_read "{\"name\":\"$N\"}")
ok "a form in one call" 'All 3 steps ran' "$(call a browser_steps "{\"name\":\"$N\",\"steps\":[{\"do\":\"type\",\"ref\":\"$(ref 'textbox.*Username' "$page")\",\"text\":\"tomsmith\"},{\"do\":\"type\",\"ref\":\"$(ref 'textbox.*Password' "$page")\",\"text\":\"wrong\"},{\"do\":\"click\",\"ref\":\"$(ref 'button.*Login' "$page")\"}]}")"
O=$(name "$(call b browser_open "{\"url\":\"$site/secure\",\"logins\":\"demo\"}")")
ok "another agent's logins of the same name: not logged in" 'login page' "$(call b browser_read "{\"name\":\"$O\"}")"

echo "== who may do what"
ok "an agent closes its browser" "Closed" "$(call b browser_close "{\"name\":\"$O\"}")"
ok "its name opens it again" "$O" "$(call b browser_open "{\"name\":\"$O\"}")"
ok "one more than the limit" 'in use' "$(call a browser_open '{}')"
ok "another agent's browser" 'unknown name' "$(call b browser_read "{\"name\":\"$A\"}")"
ok "a name that does not exist" 'unknown name' "$(call a browser_read '{"name":"m-00000000"}')"
ok "the chat cannot act as an agent" 'not allowed' "$(call host browser_read "{\"name\":\"$A\"}")"
ok "an agent cannot take the person's place" 'unknown tool' "$(call a control "{\"handle\":\"$H\",\"do\":\"take\"}")"
url=$(call host view_open "{\"handle\":\"$H\"}" | grep -oE 'http://127.0.0.1:18290/[0-9a-f]{32}/' | head -1)
code() { curl -s -o /dev/null -w '%{http_code}' "$@"; }
ok "the live view opens" 200 "$(code "$url")"
ok "an address nobody made" 404 "$(code "$AOS_DESKTOP_PUBLIC_URL/$(printf '0%.0s' {1..32})/")"
for path in api/computer-use api/sessions api/apps/metadata.yml api/switch api/command; do
    ok "closed: $path" 404404 "$(code "$url$path")$(code -X POST -H "Origin: $AOS_DESKTOP_PUBLIC_URL" "$url$path")"
done
ok "another site's page cannot connect" 403 "$(code -H 'Origin: https://other.test' "${url}api/websockets")"
ok "no upload before Take over" 403 "$(code -X POST -H "Origin: $AOS_DESKTOP_PUBLIC_URL" "${url}api/upload")"
call host control "{\"handle\":\"$H\",\"do\":\"take\"}" >/dev/null
ok "the agent waits while a person has control" 'a person has control' "$(call a browser_key "{\"name\":\"$A\",\"key\":\"Tab\"}")"
call host control "{\"handle\":\"$H\",\"do\":\"hand_back\"}" >/dev/null
ok "and goes on after Hand back" 'secure' "$(call a browser_key "{\"name\":\"$A\",\"key\":\"Tab\"}")"

echo "== files"
folder() { grep -oE 'http://[^ ]*/files/[0-9a-f]{32}/' <<<"$1" | head -1; }
out=$(call a browser_open "{\"name\":\"$N\",\"url\":\"$site/upload\"}"); F=$(folder "$out")
head -c 300000 /dev/urandom >"$T/a file.bin"
ok "the agent puts a file in" '^saved$' "$(curl -s -T "$T/a file.bin" "$F")"
page=$(call a browser_read "{\"name\":\"$N\"}")
ok "a button that takes no file says so" 'does not ask for a file' "$(call a browser_upload "{\"name\":\"$N\",\"ref\":\"$(ref 'heading' "$page")\",\"file\":\"a file.bin\"}")"
ok "a file outside the folder" 'no file with that name' "$(call a browser_upload "{\"name\":\"$N\",\"ref\":\"$(ref 'button "(Choose|Browse)' "$page")\",\"file\":\"../service.py\"}")"
call a browser_upload "{\"name\":\"$N\",\"ref\":\"$(ref 'button "(Choose|Browse)' "$page")\",\"file\":\"a file.bin\"}" >"$T/up"
page=$(call a browser_read "{\"name\":\"$N\"}")
call a browser_click "{\"name\":\"$N\",\"ref\":\"$(ref 'button "Upload' "$page")\"}" >/dev/null; sleep 2
ok "and the page gets it" 'File Uploaded' "$(cat "$T/up"; call a browser_read "{\"name\":\"$N\"}")"
call a go_headless "{\"name\":\"$A\"}" >/dev/null
call a browser_show "{\"name\":\"$N\",\"url\":\"$site/download\"}" >/dev/null
curl -s -o "$T/back" "${F}a%20file.bin"
ok "the same file is there on the screen" same "$(cmp "$T/a file.bin" "$T/back" && echo same)"
page=$(call a browser_read "{\"name\":\"$N\"}"); before=$(curl -s "$F" | wc -l)
call a browser_click "{\"name\":\"$N\",\"ref\":\"$(ref 'link ".*\.(txt|png|jpg|pdf|json|csv)' "$page")\"}" >/dev/null
for _ in $(seq 20); do [ "$(curl -s "$F" | wc -l)" -gt "$before" ] && break; sleep 0.5; done
ok "a download arrives in the folder" "^$((before + 1))$" "$(curl -s "$F" | wc -l)"
ok "no folder without its key" 404 "$(curl -s -o /dev/null -w '%{http_code}' "${F%/*/}/$(printf '0%.0s' {1..32})/")"
head -c 105000000 /dev/zero >"$T/large"
ok "a file over 100 MB" 'larger than 102400 KB' "$(curl -s -T "$T/large" "$F" 2>&1)"
curl -s -m 1 --limit-rate 1M -T "$T/large" "${F}cut.bin" -H 'Content-Length: 90000000' >/dev/null 2>&1 || true; sleep 1
ok "a file that was cut is not there" '^0$' "$(curl -s "$F" | grep -c cut.bin || true)"
call a go_headless "{\"name\":\"$N\"}" >/dev/null

echo "== what a browser reaches"
C=$(docker ps -q --filter label=com.aos-desktop-control.machine="$A")
peer=$(docker inspect -f '{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}' "$(docker ps -q --filter label=com.aos-desktop-control.machine="$N")")
here=$(ip -4 -o addr show scope global | awk '{split($4, a, "/"); print a[1]}' | sort -u)
targets="1.1.1.1:443 $peer:8081 $peer:8080 169.254.169.254:80 100.100.100.100:53 192.168.1.1:80"
for a in $here 172.30.44.1; do targets="$targets $a:22 $a:18290"; done
reached=$(docker exec -i "$C" python - $targets <<'P'
import socket, sys
from concurrent.futures import ThreadPoolExecutor
def reach(a):
    s = socket.socket(); s.settimeout(3)
    try: s.connect((a.split(":")[0], int(a.split(":")[1]))); return a
    except OSError: return ""
print("reached:", *filter(None, ThreadPoolExecutor(16).map(reach, sys.argv[1:])))
P
)
ok "the internet, but no other browser, this server, private network or tailnet ($(wc -w <<<"$targets") addresses)" '^reached: 1.1.1.1:443$' "$reached"
ok "a page inside cannot use the control port" '401: unauthorized' "$(call a browser_open "{\"name\":\"$N\",\"url\":\"http://127.0.0.1:8081/state\"}"; call a browser_read "{\"name\":\"$N\"}")"

echo "== when something fails"
out=$(call a browser_open "{\"name\":\"$N\",\"url\":\"https://nothing.invalid/\"}")
ok "a page that does not load leaves the browser open" "the browser's name is $N" "$out"
docker exec "$C" pkill -9 -o camoucat-bin || true; sleep 2
# The sweep may notice it first, and then the answer is that a new one is open.
ok "a crash is reported" 'stopped by itself|A new one is open' "$(call a browser_read "{\"name\":\"$A\"}")"
call a browser_open "{\"name\":\"$A\",\"url\":\"$site/secure\"}" >/dev/null
ok "and the logins are still there" 'secure area' "$(call a browser_read "{\"name\":\"$A\"}")"

echo "== after a restart, and when nobody uses it"
stop
ok "stopping closes every browser" '^0$' "$(machines)"
start
ok "the same name goes on in a new browser, and says so" 'was closed' "$(call a browser_open "{\"name\":\"$A\"}")"
ok "still logged in" 'secure area' "$(call a browser_read "{\"name\":\"$A\"}")"
for _ in $(seq 30); do [ "$(machines)" = 0 ] && break; sleep 3; done
ok "closed after the idle time" '^0$' "$(machines)"
ok "no typed text, key or cookie in the log" '^0$' "$(grep -cE "SuperSecret|$(cat "$T/a" "$T/b" "$T/host" | paste -sd'|')|rack.session" "$T/log" || true)"
echo "all good"
