#!/bin/sh
set -eu
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL

if [ "$(id -u)" -ne 0 ] || [ "$#" -ne 1 ]; then
  echo "Expected root and one registered site account" >&2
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
if [ "${#site}" -gt 24 ]; then
  echo "Site account is too long" >&2
  exit 1
fi

uid=$(id -u -- "$site")
if [ "$uid" -eq 0 ] ||
   [ "$(getent passwd | awk -F: -v uid="$uid" '$3 == uid { count++ } END { print count+0 }')" -ne 1 ]; then
  echo "Site UID must be unique and non-root" >&2
  exit 1
fi

for parent in /usr/local/share /usr/local/share/nusapanel /usr/local/share/nusapanel/sites; do
  if [ -L "$parent" ] || [ ! -d "$parent" ] || [ "$(stat -c %u -- "$parent")" -ne 0 ] ||
     [ -n "$(find "$parent" -maxdepth 0 -perm /022 -print -quit)" ]; then
    echo "Site registration parent is not protected: $parent" >&2
    exit 1
  fi
done
marker="/usr/local/share/nusapanel/sites/$site"
if [ -L "$marker" ] || [ ! -f "$marker" ] || [ "$(stat -c %u -- "$marker")" -ne 0 ] ||
   [ -n "$(find "$marker" -maxdepth 0 -perm /022 -print -quit)" ]; then
  echo "Site is not registered by the administrator" >&2
  exit 1
fi

for parent in /srv/nusapanel/sites /srv/nusapanel/sites/managed \
  "/srv/nusapanel/sites/managed/$site"; do
  if [ -L "$parent" ] || [ ! -d "$parent" ] || [ "$(stat -c %u -- "$parent")" -ne 0 ] ||
     [ -n "$(find "$parent" -maxdepth 0 -perm /022 -print -quit)" ]; then
    echo "Site directory parent is not protected: $parent" >&2
    exit 1
  fi
done
public="/srv/nusapanel/sites/managed/$site/public"
if [ -L "$public" ] || [ ! -d "$public" ] || [ "$(stat -c %u -- "$public")" -ne "$uid" ]; then
  echo "Site public directory is not owned by its site account" >&2
  exit 1
fi

mountpoint=/srv/nusapanel/sites/managed
if ! mount_info=$(findmnt -rn -M "$mountpoint" -o FSTYPE,OPTIONS) ||
   [ "${mount_info%% *}" != xfs ] ||
   ! printf '%s\n' "${mount_info#xfs }" | grep -Eq '(^|,)(uquota|usrquota)(,|$)' ||
   ! printf '%s\n' "${mount_info#xfs }" | grep -Eq '(^|,)rw(,|$)'; then
  echo "Managed site filesystem must be mounted read-write as XFS with user quotas" >&2
  exit 1
fi

lockdir=/run/nusapanel-quota
if [ -L "$lockdir" ] || { [ -e "$lockdir" ] &&
   { [ ! -d "$lockdir" ] || [ "$(stat -c %u -- "$lockdir")" -ne 0 ] ||
     [ -n "$(find "$lockdir" -maxdepth 0 -perm /077 -print -quit)" ]; }; }; then
  echo "Quota lock directory is not protected" >&2
  exit 1
fi
install -d -o root -g root -m 0700 "$lockdir"
if [ -L "$lockdir/set.lock" ] || { [ -e "$lockdir/set.lock" ] &&
   { [ ! -f "$lockdir/set.lock" ] || [ "$(stat -c %u -- "$lockdir/set.lock")" -ne 0 ]; }; }; then
  echo "Quota lock file is not protected" >&2
  exit 1
fi
exec 9>"$lockdir/set.lock"
if ! flock -w 30 9; then
  echo "Another site quota operation is in progress" >&2
  exit 1
fi

if ! xfs_quota -x -c "limit -u bhard=512m ihard=50000 $uid" "$mountpoint"; then
  echo "Could not set the site UID hard quotas" >&2
  exit 1
fi
if ! /usr/local/libexec/nusapanel-quota-check "$public" "$uid"; then
  echo "Quota limits were written but verification failed; inspect XFS quota state" >&2
  exit 1
fi
printf 'Enforced 512 MiB and 50000 inode limits for %s\n' "$site"
