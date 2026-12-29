#!/bin/sh
set -eu
umask 077
if [ ! -e site ] && [ ! -e data ] && [ ! -e public ]; then
  cp -R /opt/sample site
fi
test -d site/content/blog || { echo 'Missing site/content/blog in /state' >&2; exit 1; }
mkdir -p data
exec /usr/local/bin/wish
