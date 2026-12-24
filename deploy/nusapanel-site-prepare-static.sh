#!/bin/sh
set -eu
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL

if [ "$(id -u)" -ne 0 ] || [ "$#" -ne 1 ]; then
  echo "Expected root and one new site account" >&2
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

mountpoint=/srv/nusapanel/sites/managed
registry=/usr/local/share/nusapanel/sites
directory="$mountpoint/$site"
public="$directory/public"
marker="$registry/$site"
setter=/usr/local/libexec/nusapanel-site-quota-set

for parent in /srv /srv/nusapanel /srv/nusapanel/sites "$mountpoint" \
  /usr/local/share /usr/local/share/nusapanel /run; do
  if [ -L "$parent" ] || [ ! -d "$parent" ] || [ "$(stat -c %u -- "$parent")" -ne 0 ] ||
     [ -n "$(find "$parent" -maxdepth 0 -perm /022 -print -quit)" ]; then
    echo "Site provisioning parent is not protected: $parent" >&2
    exit 1
  fi
done
if ! mount_info=$(findmnt -rn -M "$mountpoint" -o FSTYPE,OPTIONS) ||
   [ "${mount_info%% *}" != xfs ] ||
   ! printf '%s\n' "${mount_info#xfs }" | grep -Eq '(^|,)(usrquota|uquota)(,|$)' ||
   ! printf '%s\n' "${mount_info#xfs }" | grep -Eq '(^|,)rw(,|$)'; then
  echo "Managed site storage must be mounted as writable XFS with user quotas" >&2
  exit 1
fi
if [ ! -x "$setter" ] || ! id -u nusaweb >/dev/null; then
  echo "The quota helper and nusaweb service account must be installed first" >&2
  exit 1
fi

exec 9>/run/nusapanel-site-provision.lock
if ! flock -w 30 9; then
  echo "Another site provisioning operation is in progress" >&2
  exit 1
fi
if [ -L "$registry" ] || { [ -e "$registry" ] &&
   { [ ! -d "$registry" ] || [ "$(stat -c %u -- "$registry")" -ne 0 ] ||
     [ -n "$(find "$registry" -maxdepth 0 -perm /022 -print -quit)" ]; }; }; then
  echo "Site registry is not protected" >&2
  exit 1
fi
install -d -o root -g root -m 0755 "$registry"
if [ -e "$directory" ] || [ -L "$directory" ] || [ -e "$marker" ] || [ -L "$marker" ] ||
   getent passwd "$site" >/dev/null || getent group "$site" >/dev/null; then
  echo "Site account, group, directory, or registration already exists" >&2
  exit 1
fi

created_user=0
created_directory=0
created_public=0
created_marker=0
quota_attempted=0
uid=
rollback() {
  result=$?
  trap - EXIT
  trap '' HUP INT TERM
  failed=0
  if [ "$created_marker" -eq 1 ]; then rm -- "$marker" || failed=1; fi
  if [ "$created_public" -eq 1 ]; then rmdir -- "$public" || failed=1; fi
  if [ "$created_directory" -eq 1 ]; then rmdir -- "$directory" || failed=1; fi
  if [ "$failed" -eq 0 ] && [ "$quota_attempted" -eq 1 ]; then
    xfs_quota -x -c "limit -u bsoft=0 bhard=0 isoft=0 ihard=0 $uid" "$mountpoint" || failed=1
  fi
  if [ "$failed" -eq 0 ] && [ "$created_user" -eq 1 ]; then
    userdel -- "$site" || failed=1
    if getent group "$site" >/dev/null; then groupdel -- "$site" || failed=1; fi
  fi
  if [ "$failed" -ne 0 ]; then
    echo "Rollback incomplete for $site; inspect its filesystem, quota, and identity before retrying" >&2
    exit 1
  fi
  echo "Static site preparation failed for $site; completed changes were rolled back" >&2
  exit "$result"
}
trap rollback EXIT
trap 'exit 1' HUP INT TERM

if ! useradd --system --user-group --no-create-home --home-dir "$directory" \
  --shell /usr/sbin/nologin -- "$site"; then
  echo "Could not create site identity; inspect account state before retrying" >&2
  exit 1
fi
created_user=1
uid=$(id -u -- "$site")
mkdir -m 0700 -- "$directory"
created_directory=1
mkdir -m 0700 -- "$public"
created_public=1
chown -- "$site:$site" "$public"
setfacl -m u:nusaweb:r-x -- "$public"
(set -C; : > "$marker")
created_marker=1
printf 'static\n' > "$marker"
chmod 0644 "$marker"
quota_attempted=1
"$setter" "$site"
chmod 0711 "$directory"

trap - EXIT HUP INT TERM
printf 'Prepared static site root %s (UID %s); no route or runtime was enabled\n' "$public" "$uid"
