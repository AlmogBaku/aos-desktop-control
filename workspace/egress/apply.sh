#!/bin/sh
# aos-desktop egress rules (API.md §4/§8), kept every 5 s in two chains of our own (rebuilt only on
# drift, and then atomically via iptables-restore):
#   AOS-DESKTOP-IN  (jumped from INPUT):       workspace subnets → host           REJECT
#   AOS-DESKTOP-FWD (jumped from DOCKER-USER): workspace subnets → link-local/RFC1918/tailnet REJECT
# Env: AOS_DESKTOP_WS_SUBNETS (comma CIDRs, /24).
set -u
IPT=$(command -v iptables-nft || command -v iptables)
RESTORE=$(command -v iptables-nft-restore || command -v iptables-restore)
IN=AOS-DESKTOP-IN
FWD=AOS-DESKTOP-FWD
DENY="169.254.0.0/16 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 100.64.0.0/10" # the last is the tailnet
# REJECT with host-unreachable rather than DROP: the browser's start-up pings fail at once and
# the supervisor's probe reads EHOSTUNREACH as "denied" (a refusal would mean the host answered).
DENYJ="REJECT --reject-with icmp-host-unreachable"

ipv4_ok() { # a.b.c.d, every octet 0-255 without leading zeros (canonical: iptables -S must print it back unchanged)
    echo "$1" | grep -Eq '^((0|[1-9][0-9]{0,2})\.){3}(0|[1-9][0-9]{0,2})$' || return 1
    echo "$1" | tr '.' ' ' | awk '{ for (i = 1; i <= 4; i++) if ($i > 255) exit 1 }'
}
# subnets are /24 with a zero host octet, so the live and desired rule texts compare equal
cidr_ok() { ipv4_ok "${1%/*}" && [ "${1#*/}" = "24" ] && [ "${1##*.}" = "0/24" ]; }
validate() {
    [ -n "$AOS_DESKTOP_WS_SUBNETS" ] || { echo "[egress] no workspace subnets" >&2; return 1; }
    for subnet in $(echo "$AOS_DESKTOP_WS_SUBNETS" | tr ',' ' '); do
        cidr_ok "$subnet" || { echo "[egress] bad workspace subnet (canonical a.b.c.0/24 required): $subnet" >&2; return 1; }
    done
}

# Legacy rules an earlier generation put directly into INPUT/DOCKER-USER: delete by line number.
purge_legacy() {
    for chain in INPUT DOCKER-USER; do
        $IPT -L "$chain" --line-numbers -n 2>/dev/null | awk '/aos-desktop (deny|training)/ {print $1}' | sort -rn | while read -r n; do
            $IPT -D "$chain" "$n" || true
        done
    done
}

desired() { # the two chains as iptables-restore text (declaring a chain flushes and refills it in ONE commit)
    echo '*filter'
    echo ":$IN - [0:0]"
    echo ":$FWD - [0:0]"
    for subnet in $(echo "$AOS_DESKTOP_WS_SUBNETS" | tr ',' ' '); do
        echo "-A $IN -s $subnet -j $DENYJ"
    done
    for subnet in $(echo "$AOS_DESKTOP_WS_SUBNETS" | tr ',' ' '); do
        # its own network holds only it and the practice page; hosts with bridge-nf-call-iptables=1
        # send that traffic through here too (the server's own address is INPUT, rejected above)
        echo "-A $FWD -s $subnet -d $subnet -j RETURN"
        for dest in $DENY; do
            echo "-A $FWD -s $subnet -d $dest -j $DENYJ"
        done
    done
    echo 'COMMIT'
}
live() { # the two chains as currently installed, in the same -A form (empty when a chain is missing)
    { $IPT -S "$IN" 2>/dev/null; $IPT -S "$FWD" 2>/dev/null; } | grep '^-A'
}
apply() {
    want=$(desired)
    if [ "$(echo "$want" | grep '^-A')" != "$(live)" ]; then
        # One transaction: the kernel swaps the chain contents at COMMIT, so there is never an
        # empty chain behind the jumps (flush-then-append left a fail-open gap between execs).
        echo "$want" | $RESTORE --noflush || return 1
        echo "[egress] rules applied"
    fi
    # The jumps are checked every cycle regardless: a dockerd restart flushes DOCKER-USER (and so
    # the jump) while our chains stay intact and would otherwise never be re-attached.
    $IPT -N DOCKER-USER 2>/dev/null || true
    ok=0
    # INPUT: the jump must be rule 1 (a later insert by another tool would shadow it); DOCKER-USER is
    # first in FORWARD by Docker's design, so presence is enough there.
    if [ "$($IPT -S INPUT 1 2>/dev/null)" != "-A INPUT -j $IN" ]; then
        # insert first, then drop the displaced duplicate by line number: two jumps coexisting is
        # harmless, an instant without one is not
        { $IPT -I INPUT -j "$IN" && echo "[egress] INPUT jump (re)placed at rule 1"; } || ok=1
        $IPT -L INPUT --line-numbers -n 2>/dev/null | awk -v c="$IN" '$2 == c {print $1}' | sed -n '2,$p' | sort -rn | while read -r n; do
            $IPT -D INPUT "$n" || true
        done
    fi
    $IPT -C DOCKER-USER -j "$FWD" 2>/dev/null || { $IPT -I DOCKER-USER -j "$FWD" && echo "[egress] DOCKER-USER jump re-attached"; } || ok=1
    return $ok
}

echo "[egress] backend: $IPT; subnets: $AOS_DESKTOP_WS_SUBNETS"
validate || exit 1 # never healthy → workspaces and the recorder never start (fail closed)
purge_legacy
while :; do
    if apply; then touch /tmp/applied; else rm -f /tmp/applied; echo "[egress] apply failed (retrying in 5 s)" >&2; fi
    sleep 5 # cheap when nothing drifted (two -S reads); bounds the window after a dockerd restart
done
