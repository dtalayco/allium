#!/usr/bin/env bash
# Run the controller against the built-in demo network: no lab, no
# docker, the map still moves. The listen port is the config's
# ALLIUM_PORT (default 48080). Extra arguments pass to the controller.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=allium-conf.sh
. "$here/allium-conf.sh"

exec "$here/../bin/allium" \
	-fixture "$here/fixture-demo.yaml" \
	-topology "$here/demo-topology.yml" \
	-listen "127.0.0.1:$ALLIUM_PORT" "$@"
