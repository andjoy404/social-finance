#!/bin/sh
# Fail-closed wrapper for golang-migrate.
# Required environment variables:
#   DB_USER, DB_PASSWORD, DB_NAME
# Optional environment variables:
#   DB_HOST (default: postgres), DB_PORT (default: 5432), DB_SSLMODE (default: disable),
#   MIGRATE_SOURCE (default: file:///migrations)
set -eu

if [ -z "${DB_USER:-}" ] || [ -z "${DB_PASSWORD:-}" ] || [ -z "${DB_NAME:-}" ]; then
  echo "ERROR: DB_USER, DB_PASSWORD, and DB_NAME must be explicitly set before running migrations." >&2
  exit 1
fi

DB_HOST="${DB_HOST:-postgres}"
DB_PORT="${DB_PORT:-5432}"
DB_SSLMODE="${DB_SSLMODE:-disable}"
MIGRATE_SOURCE="${MIGRATE_SOURCE:-file:///migrations}"

MIGRATIONS_DIR="${MIGRATE_SOURCE#file://}"
if [ ! -d "$MIGRATIONS_DIR" ] || [ -z "$(ls -A "$MIGRATIONS_DIR" 2>/dev/null)" ]; then
  echo "ERROR: migrations directory '$MIGRATIONS_DIR' is missing or empty." >&2
  exit 1
fi

# Percent-encode userinfo components so special characters in passwords never break the PostgreSQL URI.
urlencode() {
  printf '%s' "$1" | od -An -tx1 | tr -d ' \n' | sed 's/../%&/g'
}

ENC_USER="$(urlencode "$DB_USER")"
ENC_PASS="$(urlencode "$DB_PASSWORD")"
DB_URL="postgres://${ENC_USER}:${ENC_PASS}@${DB_HOST}:${DB_PORT}/${DB_NAME}?sslmode=${DB_SSLMODE}"

echo "Running golang-migrate ($*) against ${DB_HOST}:${DB_PORT}/${DB_NAME} (sslmode=${DB_SSLMODE}, source=${MIGRATE_SOURCE})"
exec migrate -source "$MIGRATE_SOURCE" -database "$DB_URL" "$@"
