#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

if [ "$#" -ne 1 ]; then
  echo "Expected one site account" >&2
  exit 1
fi
site=$1
case "$site" in
  nusa-s-[a-z0-9]*) ;;
  *) echo "Invalid site account" >&2; exit 1 ;;
esac
case "$site" in
  *[!a-z0-9-]*|*--*|*-) echo "Invalid site account" >&2; exit 1 ;;
esac
if [ "${#site}" -gt 24 ] || [ "$(id -un)" != "$site" ]; then
  echo "Unexpected site account" >&2
  exit 1
fi
marker="/usr/local/share/nusapanel/sites/$site"
if [ "$(stat -c %s -- "$marker")" -gt 72 ]; then
  echo "Invalid PHP image identifier" >&2
  exit 1
fi
image=$(cat -- "$marker")
case "$image" in
  sha256:*) ;;
  *) echo "Invalid PHP image identifier" >&2; exit 1 ;;
esac
digest=${image#sha256:}
case "$digest" in
  ''|*[!0-9a-f]*) echo "Invalid PHP image identifier" >&2; exit 1 ;;
esac
if [ "${#digest}" -ne 64 ]; then
  echo "Invalid PHP image identifier" >&2
  exit 1
fi

set --
database_marker="/usr/local/share/nusapanel/site-databases/$site"
if [ -e "$database_marker" ] || [ -L "$database_marker" ]; then
  expected="n$(printf '%s' "$site" | od -An -tx1 | tr -d ' \n')"
  if [ -L "$database_marker" ] || [ ! -f "$database_marker" ] ||
     [ "$(stat -c %u -- "$database_marker")" -ne 0 ] ||
     [ "$(stat -c %s -- "$database_marker")" -gt 50 ] ||
     [ "$(cat -- "$database_marker")" != "$expected" ]; then
    echo "Invalid database registration" >&2
    exit 1
  fi
  set -- "--volume=/run/mysqld/mysqld.sock:/run/mysqld/mysqld.sock:ro"
fi

exec /usr/bin/podman --cgroup-manager=cgroupfs run --replace --rm --pull=never \
  "--name=nusapanel-php-$site" --cgroupns=private --network=none --read-only \
  --cap-drop=all --security-opt=no-new-privileges --user=0:0 \
  --tmpfs=/tmp:rw,noexec,nosuid,nodev,size=16m \
  "--volume=/run/nusapanel-fpm/$site:/run/nusapanel:rw" \
  "--volume=/srv/nusapanel/sites/managed/$site/public:/var/www/html:rw" \
  --volume=/usr/local/share/nusapanel/php-fpm.conf:/etc/nusapanel-php-fpm.conf:ro \
  "$@" \
  --entrypoint=/usr/local/sbin/php-fpm "$image" -F -R -y /etc/nusapanel-php-fpm.conf
