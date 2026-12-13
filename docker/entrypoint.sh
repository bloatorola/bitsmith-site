#!/bin/sh
set -e
mkdir -p /data/photos /data/icons
if [ "$(id -u)" = "0" ]; then
  chown -R app:app /data
  exec su-exec app /usr/local/bin/bitsmith
fi
exec /usr/local/bin/bitsmith
