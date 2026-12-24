#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

if [ "$(id -u)" -ne 0 ] || [ "$#" -ne 2 ]; then
  echo "Expected root, an absolute SQL dump path, and a database name" >&2
  exit 1
fi
dump=$1
database=$2
case "$dump" in
  /*) ;;
  *) echo "Dump path must be absolute" >&2; exit 1 ;;
esac
case "$database" in
  ''|*[!a-z0-9_]*) echo "Invalid database name" >&2; exit 1 ;;
esac
if [ "${#database}" -gt 64 ]; then
  echo "Database name is too long" >&2
  exit 1
fi
dump_dir=$(CDPATH= cd -- "$(dirname -- "$dump")" && pwd -P)
dump="$dump_dir/$(basename -- "$dump")"
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd -P)
check_parents() {
  directory=$1
  while :; do
    if [ ! -d "$directory" ] || [ "$(stat -c %u -- "$directory")" -ne 0 ] ||
       [ -n "$(find "$directory" -maxdepth 0 -perm /022 -print -quit)" ]; then
      echo "Restore test paths must have root-owned, protected parent directories" >&2
      exit 1
    fi
    [ "$directory" != / ] || break
    directory=$(dirname -- "$directory")
  done
}
check_parents "$dump_dir"
check_parents "$script_dir"
if [ -L "$dump" ] || [ ! -f "$dump" ] || [ "$(stat -c %u -- "$dump")" -ne 0 ] ||
   [ -n "$(find "$dump" -maxdepth 0 -perm /077 -print -quit)" ]; then
  echo "Dump must be a root-owned regular file inaccessible to other users" >&2
  exit 1
fi
worker="$script_dir/nusapanel-restore-test-worker.sh"
if [ -L "$worker" ] || [ ! -f "$worker" ] || [ "$(stat -c %u -- "$worker")" -ne 0 ] ||
   [ -n "$(find "$worker" -maxdepth 0 -perm /022 -print -quit)" ]; then
  echo "Restore test worker must be protected and owned by root" >&2
  exit 1
fi

random=$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')
unit="nusapanel-restore-test-$random"
systemd-run --wait --collect --unit "$unit" \
  -p DynamicUser=yes -p PrivateNetwork=yes -p RestrictAddressFamilies=AF_UNIX \
  -p NoNewPrivileges=yes -p PrivateDevices=yes -p PrivateTmp=yes \
  -p ProtectSystem=strict -p ProtectHome=yes -p ProtectProc=invisible \
  -p ProtectKernelTunables=yes -p ProtectKernelModules=yes -p ProtectControlGroups=yes \
  -p RestrictSUIDSGID=yes -p LockPersonality=yes -p UMask=0077 \
  -p 'InaccessiblePaths=/var/lib/mysql /run/mysqld /etc/nusapanel /var/lib/nusapanel /srv/nusapanel' \
  -p MemoryMax=384M -p MemorySwapMax=0 -p CPUQuota=50% -p TasksMax=64 \
  -p RuntimeMaxSec=180 -p "RuntimeDirectory=$unit" -p RuntimeDirectoryMode=0700 \
  -p "StandardInput=file:$dump" -p "LoadCredential=worker:$worker" \
  /bin/sh -c 'exec /bin/sh "$CREDENTIALS_DIRECTORY/worker" "$@"' sh "$unit" "$database"
