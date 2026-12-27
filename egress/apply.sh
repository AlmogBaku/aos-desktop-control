#!/bin/sh
# What a machine may reach: the internet, and nothing private. Two chains of our own, checked every 5 s:
#   AOS-MACHINES-IN  (from INPUT):       machines → this server   only answers to the server's own requests
#   AOS-MACHINES-FWD (from DOCKER-USER): machines → link-local, private networks, the tailnet   refused
set -u
SUBNET=172.30.44.0/24 # server/internal/machine/docker.go makes the network with this range
IPT=$(command -v iptables-nft || command -v iptables)
RESTORE=$(command -v iptables-nft-restore || command -v iptables-restore)
IN=AOS-MACHINES-IN
FWD=AOS-MACHINES-FWD
PRIVATE="169.254.0.0/16 10.0.0.0/8 172.16.0.0/12 192.168.0.0/16 100.64.0.0/10" # the last is the tailnet
REFUSE="REJECT --reject-with icmp-host-unreachable" # a DROP would make the browser wait

desired() { # as iptables-restore text: naming a chain empties and fills it in one step
    echo '*filter'
    echo ":$IN - [0:0]"
    echo ":$FWD - [0:0]"
    echo "-A $IN -s $SUBNET -m conntrack --ctstate ESTABLISHED -j RETURN"
    echo "-A $IN -s $SUBNET -j $REFUSE"
    for to in $PRIVATE; do
        echo "-A $FWD -s $SUBNET -d $to -j $REFUSE"
    done
    echo 'COMMIT'
}
live() { { $IPT -S "$IN" 2>/dev/null; $IPT -S "$FWD" 2>/dev/null; } | grep '^-A'; }

apply() {
    want=$(desired)
    if [ "$(echo "$want" | grep '^-A')" != "$(live)" ]; then
        echo "$want" | $RESTORE --noflush || return 1
        echo "[egress] rules applied"
    fi
    # A restart of Docker empties DOCKER-USER and leaves our chains, so the jumps are checked each time.
    $IPT -N DOCKER-USER 2>/dev/null || true
    $IPT -C DOCKER-USER -j "$FWD" 2>/dev/null || $IPT -I DOCKER-USER -j "$FWD" || return 1
    # Ours must be the first rule of INPUT. Insert before deleting, so that one is always there.
    if [ "$($IPT -S INPUT 1 2>/dev/null)" != "-A INPUT -j $IN" ]; then
        $IPT -I INPUT -j "$IN" || return 1
        $IPT -L INPUT --line-numbers -n | awk -v c="$IN" '$2 == c {print $1}' | sed -n '2,$p' | sort -rn | while read -r n; do
            $IPT -D INPUT "$n" || true
        done
    fi
}

while :; do
    if apply; then touch /tmp/applied; else rm -f /tmp/applied; echo "[egress] failed, trying again in 5 s" >&2; fi
    sleep 5
done
