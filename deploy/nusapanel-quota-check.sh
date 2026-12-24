#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL

if [ "$(id -u)" -ne 0 ] || [ "$#" -ne 2 ]; then
  echo "Expected root, a site directory and a non-root UID" >&2
  exit 1
fi
directory=$1
uid=$2
case "$uid" in
  ''|*[!0-9]*|0*) echo "Invalid site UID" >&2; exit 1 ;;
esac
if [ ! -d "$directory" ] || [ -L "$directory" ]; then
  echo "Invalid site directory" >&2
  exit 1
fi

if ! mount_info=$(findmnt -rn -T "$directory" -o TARGET,FSTYPE,OPTIONS); then
  echo "Cannot inspect site filesystem" >&2
  exit 1
fi
set -f
# Mount paths used for sites must not contain whitespace or findmnt escapes.
set -- $mount_info
if [ "$#" -ne 3 ] || [ "$2" != xfs ]; then
  echo "Site must be on an XFS filesystem with user quota" >&2
  exit 1
fi
mountpoint=$1
case "$mountpoint" in
  *\\*) echo "Invalid site filesystem mount path" >&2; exit 1 ;;
esac
case ",$3," in
  *,usrquota,*|*,uquota,*) ;;
  *) echo "Site filesystem user quota is not enabled" >&2; exit 1 ;;
esac
case ",$3," in
  *,rw,*) ;;
  *) echo "Site filesystem must be mounted read-write" >&2; exit 1 ;;
esac

if ! state=$(xfs_quota -x -c 'state -u' "$mountpoint" 2>&1) ||
   ! printf '%s\n' "$state" | grep -Fxq '  Accounting: ON' ||
   ! printf '%s\n' "$state" | grep -Fxq '  Enforcement: ON'; then
  echo "Site filesystem user quota accounting or enforcement is inactive" >&2
  exit 1
fi

for resource in b i; do
  if ! quota=$(xfs_quota -x -c "quota -u -n -N -$resource -v $uid" "$mountpoint" 2>&1) ||
     ! printf '%s\n' "$quota" | awk -v mountpoint="$mountpoint" '
       NR == 1 && NF == 7 && $7 == mountpoint && $4 ~ /^[0-9]+$/ && $4 + 0 > 0 { valid = 1; next }
       { invalid = 1 }
       END { exit !(NR == 1 && valid && !invalid) }
     '; then
    echo "Site UID must have an enforced nonzero hard $resource quota" >&2
    exit 1
  fi
done
