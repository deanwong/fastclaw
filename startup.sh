#!/usr/bin/env bash
set -euo pipefail

FASTCLAW_HOME=~/.fastclaw

mkdir -p "${FASTCLAW_HOME}/skills" "${FASTCLAW_HOME}/workspace-materialized" "${FASTCLAW_HOME}/blobs"

exec bin/fastclaw gateway "$@"
