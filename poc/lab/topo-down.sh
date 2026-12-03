#!/usr/bin/env bash
# Tear down the lab started by topo-up.sh. The generated lab directory
# under $SONIC_LAB is left in place; topo-up.sh regenerates it.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
# shellcheck source=lab-env.sh
. "$here/lab-env.sh"

if [ ! -f "$lab_dir/docker-compose.yml" ]; then
	echo "No lab at $lab_dir; nothing to do."
	exit 0
fi
(cd "$lab_dir" && docker compose down -v --remove-orphans)
