#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
LC_ALL=C
export PATH LC_ALL

if [ "$(id -u)" -ne 0 ]; then
  echo "This Linux integration test must run as root" >&2
  exit 1
fi
script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
checker="$script_dir/nusapanel-quota-check.sh"
uid=$(id -u nobody)
work=$(mktemp -d /var/tmp/nusapanel-quota-test.XXXXXXXX)
image="$work/filesystem.img"
mountpoint="$work/mount"
loop=
mounted=0
cleanup() {
  result=$?
  trap - EXIT
  if [ "$mounted" -eq 1 ] && ! umount "$mountpoint"; then
    result=1
    echo "Unmount failed; inspect $work" >&2
    exit "$result"
  fi
  if [ -n "$loop" ] && ! losetup -d "$loop"; then
    result=1
    echo "Loop detach failed; inspect $work" >&2
    exit "$result"
  fi
  if [ -e "$work/error" ]; then rm -- "$work/error" || result=1; fi
  if [ -e "$image" ]; then rm -- "$image" || result=1; fi
  if [ -d "$mountpoint" ]; then rmdir "$mountpoint" || result=1; fi
  rmdir "$work" || result=1
  exit "$result"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

expect_rejection() {
  if sh "$checker" "$1" "$2" >/dev/null 2>&1; then
    echo "Quota check unexpectedly accepted $3" >&2
    exit 1
  fi
}

chmod 0711 "$work"
truncate -s 512M "$image"
mkfs.xfs -f -m reflink=0 "$image" >/dev/null
loop=$(losetup --find --show "$image")
mkdir "$mountpoint"
mount -t xfs "$loop" "$mountpoint"
mounted=1
expect_rejection "$mountpoint" "$uid" "a filesystem without user quotas"
umount "$mountpoint"
mounted=0
mount -t xfs -o uquota,prjquota "$loop" "$mountpoint"
mounted=1
expect_rejection "$mountpoint" "$uid" "an account without limits"
xfs_quota -x -c "limit -u bhard=8m $uid" "$mountpoint"
expect_rejection "$mountpoint" "$uid" "an account without an inode limit"
xfs_quota -x -c "limit -u ihard=20 $uid" "$mountpoint"
sh "$checker" "$mountpoint" "$uid"
expect_rejection "$mountpoint" 0 "the root UID"
expect_rejection "$mountpoint" 00 "a noncanonical root UID"

xfs_quota -x -c 'disable -u' "$mountpoint"
expect_rejection "$mountpoint" "$uid" "disabled quota enforcement"
xfs_quota -x -c 'enable -u' "$mountpoint"
mount -o remount,ro "$mountpoint"
expect_rejection "$mountpoint" "$uid" "a read-only filesystem"
mount -o remount,rw "$mountpoint"
sh "$checker" "$mountpoint" "$uid"

mkdir "$mountpoint/site"
xfs_quota -x -c "project -s -p $mountpoint/site 510001" "$mountpoint" >/dev/null
chown "$uid" "$mountpoint/site"
runuser -u nobody -- chattr -p 0 "$mountpoint/site"
runuser -u nobody -- chattr -P "$mountpoint/site"
if runuser -u nobody -- dd if=/dev/zero of="$mountpoint/site/over" bs=1M count=12 status=none 2>"$work/error"; then
  echo "Byte limit was bypassed after changing the project ID" >&2
  exit 1
fi
grep -qi quota "$work/error"
rm -- "$mountpoint/site/over" "$work/error"
if runuser -u nobody -- sh -c 'i=0; while [ "$i" -lt 30 ]; do touch "$1/inode-$i" || exit 1; i=$((i+1)); done' sh "$mountpoint/site" 2>"$work/error"; then
  echo "Inode limit was bypassed" >&2
  exit 1
fi
grep -qi quota "$work/error"
count=$(find "$mountpoint/site" -maxdepth 1 -type f | wc -l)
if [ "$count" -lt 15 ] || [ "$count" -gt 20 ]; then
  echo "Unexpected number of files created during inode test: $count" >&2
  exit 1
fi
rm -- "$work/error"
echo "Quota check and enforcement tests passed"
