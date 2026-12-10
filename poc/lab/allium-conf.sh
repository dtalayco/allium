# shellcheck shell=bash
# Allium's configuration: the git-controlled defaults and the user's
# overlay. Sourced, not executed. Sourcing this file loads the config.
#
# Resolution, last one wins:
#   1. poc/allium-defaults.conf (the defaults, next to this file's
#      parent directory)
#   2. ~/.config/allium.conf, if it exists (the user's overlay)
#   3. the environment: a value already set when a script runs wins
#      over both files
#
# The schema is the defaults file: every key it sets must resolve to
# a non-empty value, or allium_conf_load fails and the script stops.

allium_conf_dir=$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)

allium_conf_load() {
	# Values already in the environment win over both files.
	local env_port=${ALLIUM_PORT:-}
	local env_container_port=${ALLIUM_CONTAINER_PORT:-}
	local env_fwd_port=${REDIS_FWD_PORT:-}
	local env_webmesh_host_port=${WEBMESH_HOST_PORT:-}
	local env_webmesh_port=${WEBMESH_PORT:-}
	local env_log_file=${ALLIUM_LOG_FILE:-}
	local env_sonic_lab=${SONIC_LAB:-}

	# The defaults, then the user's overlay.
	. "$allium_conf_dir/allium-defaults.conf" || {
		echo "allium-conf: cannot read $allium_conf_dir/allium-defaults.conf" >&2
		return 1
	}
	if [ -f "${HOME:-}/.config/allium.conf" ]; then
		. "${HOME:-}/.config/allium.conf" || {
			echo "allium-conf: cannot read ${HOME:-}/.config/allium.conf" >&2
			return 1
		}
	fi

	# Put the environment's winners back.
	if [ -n "$env_port" ]; then ALLIUM_PORT=$env_port; fi
	if [ -n "$env_container_port" ]; then ALLIUM_CONTAINER_PORT=$env_container_port; fi
	if [ -n "$env_fwd_port" ]; then REDIS_FWD_PORT=$env_fwd_port; fi
	if [ -n "$env_webmesh_host_port" ]; then WEBMESH_HOST_PORT=$env_webmesh_host_port; fi
	if [ -n "$env_webmesh_port" ]; then WEBMESH_PORT=$env_webmesh_port; fi
	if [ -n "$env_log_file" ]; then ALLIUM_LOG_FILE=$env_log_file; fi
	if [ -n "$env_sonic_lab" ]; then SONIC_LAB=$env_sonic_lab; fi

	# Every schema key must resolve.
	local missing=
	[ -n "${ALLIUM_PORT:-}" ] || missing="$missing ALLIUM_PORT"
	[ -n "${ALLIUM_CONTAINER_PORT:-}" ] || missing="$missing ALLIUM_CONTAINER_PORT"
	[ -n "${REDIS_FWD_PORT:-}" ] || missing="$missing REDIS_FWD_PORT"
	[ -n "${WEBMESH_HOST_PORT:-}" ] || missing="$missing WEBMESH_HOST_PORT"
	[ -n "${WEBMESH_PORT:-}" ] || missing="$missing WEBMESH_PORT"
	[ -n "${ALLIUM_LOG_FILE:-}" ] || missing="$missing ALLIUM_LOG_FILE"
	[ -n "${SONIC_LAB:-}" ] || missing="$missing SONIC_LAB"
	if [ -n "$missing" ]; then
		echo "allium-conf: unset after loading:$missing." >&2
		echo "Set them in ~/.config/allium.conf or poc/allium-defaults.conf." >&2
		return 1
	fi
}

allium_conf_load
