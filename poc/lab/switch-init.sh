#!/usr/bin/env bash
# Allium switch initialization for sonic-lab switches.
#
# This file is the complete list of what the POC changes on a SONiC
# switch. Each change is an assumption about the switches Allium
# manages; see "Assumptions about managed switches" in
# doc/poc-notes/m0-sonic-access.md before adding to it.
#
# topo-up.sh mounts this script into every sonic-<switch> container at
# /allium/switch-init.sh and runs it in the background from the
# container's entrypoint, before sonic-lab's own sonic_entry.sh. It
# therefore runs on every boot, including container restarts.
#
# Environment (set by topo-up.sh):
#   COUNTER_POLL_MS   port counter poll interval in ms (default 1000)
#   REDIS_FWD_PORT    TCP port for the Redis forwarder (default 6380)
set -u

poll_ms=${COUNTER_POLL_MS:-1000}
fwd_port=${REDIS_FWD_PORT:-6380}
ready=/tmp/sonic-lab-ready

log() { echo "allium-init: $*"; }

# Wait for sonic_entry.sh to finish boot configuration. The entrypoint
# removes the marker before starting this script, so a marker from an
# earlier boot is never mistaken for this one.
log "waiting for $ready"
until [ -f "$ready" ]; do
	sleep 2
done

# Assumption A1: port counter polling is enabled. Standard SONiC
# configuration, normally on by default; this image skips the boot step
# that enables it.
log "enabling port counter polling every ${poll_ms} ms"
counterpoll port enable
counterpoll port interval "$poll_ms"

# Assumption A2 (lab only): Redis is reachable from the management
# network. SONiC binds Redis to localhost; this forwards a TCP port to
# its Unix socket without changing SONiC's Redis configuration. The
# loop restarts the forwarder if it exits.
log "forwarding TCP $fwd_port to the Redis socket"
while true; do
	socat "TCP-LISTEN:$fwd_port,fork,reuseaddr" UNIX-CONNECT:/var/run/redis/redis.sock
	log "redis forwarder exited ($?); restarting"
	sleep 1
done
