#!/usr/bin/env bash
set -euo pipefail

FASTCLAW_HOME=/app/fastclaw
FASTCLAW_PORT=18953
FASTCLAW_BIND=all
FASTCLAW_LOG_LEVEL=info
FASTCLAW_STORAGE_AUTO_MIGRATE=true

FASTCLAW_STORAGE_TYPE=postgres
FASTCLAW_STORAGE_DSN='postgres://fastclaw:fastclaw@127.0.0.1:5432/fastclaw?sslmode=disable'
FASTCLAW_DUMP_LLM_REQUEST=1
FASTCLAW_DUMP_LLM_BODY=1

# SQLite example.
# FASTCLAW_STORAGE_TYPE=sqlite
# FASTCLAW_STORAGE_DSN=
# FASTCLAW_STORAGE_AUTO_MIGRATE=true

FASTCLAW_OBJECT_STORE_TYPE=local

# Local object store root for authoritative workspace blob bytes.
# This is the local-disk equivalent of an S3 bucket/prefix, not the
# runtime-visible workspace tree.
FASTCLAW_OBJECT_STORE_LOCAL_ROOT=/app/fastclaw/blobs

export FASTCLAW_HOME
export FASTCLAW_PORT
export FASTCLAW_BIND
export FASTCLAW_LOG_LEVEL
export FASTCLAW_STORAGE_TYPE
export FASTCLAW_STORAGE_AUTO_MIGRATE
export FASTCLAW_STORAGE_DSN
export FASTCLAW_OBJECT_STORE_TYPE
export FASTCLAW_OBJECT_STORE_LOCAL_ROOT

# S3-compatible object store example.
# Enable this block only when you are ready to move off local disk.
# export FASTCLAW_OBJECT_STORE_TYPE=s3
# export FASTCLAW_OBJECT_STORE_ENDPOINT=s3.example.com
# export FASTCLAW_OBJECT_STORE_REGION=us-east-1
# export FASTCLAW_OBJECT_STORE_BUCKET=fastclaw
# export FASTCLAW_OBJECT_STORE_PREFIX=prod
# export FASTCLAW_OBJECT_STORE_ACCESSKEY=replace-me
# export FASTCLAW_OBJECT_STORE_SECRETKEY=replace-me
# export FASTCLAW_OBJECT_STORE_USESSL=true

mkdir -p "${FASTCLAW_HOME}/skills" "${FASTCLAW_HOME}/workspace-materialized" "${FASTCLAW_OBJECT_STORE_LOCAL_ROOT}"

exec fastclaw gateway "$@"
