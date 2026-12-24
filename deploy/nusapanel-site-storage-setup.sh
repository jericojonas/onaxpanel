#!/bin/sh
set -eu
umask 077
PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL

if [ "$(id -u)" -ne 0 ] || [ "$#" -ne 0 ]; then
  echo "Expected root and no arguments" >&2
  exit 1
fi

image=/var/lib/nusapanel-sites.img
mountpoint=/srv/nusapanel/sites/managed
# NUSAPANEL_SITES_GB selects the reserved size (default 64 GiB); 16 GiB must stay free.
size_gib=${NUSAPANEL_SITES_GB:-64}
case "$size_gib" in
  ''|*[!0-9]*|0*) echo "NUSAPANEL_SITES_GB must be a positive whole number" >&2; exit 1 ;;
esac
size_bytes=$((size_gib * 1073741824))
minimum_free_bytes=$(((size_gib + 16) * 1073741824))
lock=/run/nusapanel-site-storage-setup.lock
created=0
formatted=0
fstab_temp=

if [ -L /var/lib ] || [ ! -d /var/lib ] ||
   [ "$(stat -c %u -- /var/lib)" -ne 0 ] ||
   [ -L /srv/nusapanel/sites ] || [ ! -d /srv/nusapanel/sites ] ||
   [ "$(stat -c %u -- /srv/nusapanel/sites)" -ne 0 ] ||
   [ -L /etc/fstab ] || [ ! -f /etc/fstab ] || [ "$(stat -c %u -- /etc/fstab)" -ne 0 ]; then
  echo "Site-storage parent paths are not protected" >&2
  exit 1
fi

exec 9>"$lock"
if ! flock -n 9; then
  echo "Another site-storage setup is in progress" >&2
  exit 1
fi
if [ -e "$image" ] || [ -L "$image" ] || [ -e "$mountpoint" ] || [ -L "$mountpoint" ] ||
   grep -Fq "$image" /etc/fstab || grep -Fq "$mountpoint" /etc/fstab; then
  echo "Site storage already exists or is partially configured; inspect it before retrying" >&2
  exit 1
fi
if [ -n "$(find /srv/nusapanel/sites -mindepth 1 -maxdepth 1 -name managed -print -quit)" ]; then
  echo "Site-storage mountpoint unexpectedly exists" >&2
  exit 1
fi
available=$(df -B1 --output=avail /var/lib | awk 'NR == 2 { print $1 }')
case "$available" in
  ''|*[!0-9]*) echo "Cannot determine free disk space" >&2; exit 1 ;;
esac
if [ "$available" -lt "$minimum_free_bytes" ]; then
  echo "At least $((size_gib + 16)) GiB must be free before reserving the ${size_gib} GiB site filesystem" >&2
  exit 1
fi
if ! command -v fallocate >/dev/null || ! command -v mkfs.xfs >/dev/null ||
   ! command -v xfs_quota >/dev/null; then
  echo "fallocate, mkfs.xfs, and xfs_quota are required" >&2
  exit 1
fi

cleanup() {
  result=$?
  trap - EXIT HUP INT TERM
  if [ -n "$fstab_temp" ]; then
    rm -f -- "$fstab_temp" || result=1
  fi
  if [ "$created" -eq 1 ] && [ "$formatted" -eq 0 ]; then
    rm -f -- "$image" || result=1
  fi
  exit "$result"
}
trap cleanup EXIT HUP INT TERM

if ! (set -C; : > "$image"); then
  echo "Could not create the exclusive site-storage image file" >&2
  exit 1
fi
created=1
chmod 0600 "$image"
if ! fallocate -l "$size_bytes" "$image"; then
  echo "Could not reserve the full ${size_gib} GiB site-storage image" >&2
  exit 1
fi
allocated=$(stat -c %b "$image")
case "$allocated" in
  ''|*[!0-9]*) echo "Cannot verify allocated site-storage blocks" >&2; exit 1 ;;
esac
if [ $((allocated * 512)) -lt "$size_bytes" ]; then
  echo "Site-storage image is sparse; refusing to use it for enforced quotas" >&2
  exit 1
fi
if ! mkfs.xfs -f -m reflink=0 "$image" >/dev/null; then
  echo "Could not format the reserved site-storage image" >&2
  exit 1
fi
formatted=1
install -d -o root -g root -m 0755 "$mountpoint"

fstab_temp=$(mktemp /etc/.fstab.nusapanel.XXXXXXXX)
if ! cat /etc/fstab > "$fstab_temp" ||
   ! printf '%s %s xfs loop,uquota,prjquota,noatime,nofail 0 0\n' "$image" "$mountpoint" >> "$fstab_temp"; then
  echo "Could not stage the site-storage mount entry" >&2
  exit 1
fi
chown root:root "$fstab_temp"
chmod 0644 "$fstab_temp"
if ! sync "$fstab_temp" || ! mv -- "$fstab_temp" /etc/fstab; then
  echo "Could not install the site-storage mount entry" >&2
  exit 1
fi
fstab_temp=
trap - EXIT HUP INT TERM
systemctl daemon-reload
if ! mount "$mountpoint"; then
  echo "Filesystem image and fstab entry are preserved; inspect mount errors before retrying" >&2
  exit 1
fi
if ! mount_info=$(findmnt -rn -M "$mountpoint" -o FSTYPE,OPTIONS) ||
   [ "${mount_info%% *}" != xfs ] ||
   ! printf '%s\n' "$mount_info" | grep -Eq '(^|,)uquota(,|$)|(^|,)usrquota(,|$)'; then
  echo "Mounted site storage is not XFS with user quota enabled" >&2
  exit 1
fi
if ! state=$(xfs_quota -x -c 'state -u' "$mountpoint" 2>&1) ||
   ! printf '%s\n' "$state" | grep -Fxq '  Accounting: ON' ||
   ! printf '%s\n' "$state" | grep -Fxq '  Enforcement: ON'; then
  echo "XFS user quota enforcement did not become active" >&2
  exit 1
fi
echo "Reserved and mounted ${size_gib} GiB XFS site storage with user quota enforcement"
