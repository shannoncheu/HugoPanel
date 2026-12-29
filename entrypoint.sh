#!/bin/sh
set -eu
umask 022

SITE_DIR="${SITE_DIR:-/state/site}"
DATA_DIR="${DATA_DIR:-/state/data}"
RELEASES_DIR="${RELEASES_DIR:-/state/releases}"
PUBLIC_DIR="${PUBLIC_DIR:-/state/public}"

export SITE_DIR DATA_DIR RELEASES_DIR PUBLIC_DIR

if [ ! -e "$SITE_DIR" ] && [ ! -e "$DATA_DIR" ] && [ ! -e "$RELEASES_DIR" ] && [ ! -e "$PUBLIC_DIR" ]; then
  mkdir -p "$(dirname "$SITE_DIR")"
  cp -R /opt/sample "$SITE_DIR"
  find "$SITE_DIR" -type d -exec chmod 755 {} +
  find "$SITE_DIR" -type f -exec chmod 644 {} +
fi

test -d "$SITE_DIR/content/blog" || { echo "Missing $SITE_DIR/content/blog" >&2; exit 1; }

mkdir -p "$DATA_DIR"
chmod 700 "$DATA_DIR"
for f in "$DATA_DIR"/wish.db "$DATA_DIR"/wish.db-wal "$DATA_DIR"/wish.db-shm "$DATA_DIR"/wish.db-journal; do
  if [ -f "$f" ]; then
    chmod 600 "$f"
  fi
done

mkdir -p "$RELEASES_DIR"
chmod 755 "$RELEASES_DIR"

exec /usr/local/bin/wish
