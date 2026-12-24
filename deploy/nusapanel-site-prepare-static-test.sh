#!/bin/sh
set -eu
PATH=/usr/sbin:/usr/bin:/sbin:/bin
export PATH

if [ "$(id -u)" -ne 0 ] || [ "$#" -ne 0 ]; then
  echo "This Linux integration test must run as root with no arguments" >&2
  exit 1
fi

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
work=$(mktemp -d /var/tmp/nusapanel-static-test.XXXXXXXX)
trap 'rmdir -- "$work"' EXIT

unshare --mount --propagation private sh -eu -s "$work" "$script_dir" <<'TEST'
work=$1
scripts=$2
site=nusa-s-static-test
mountpoint=/srv/nusapanel/sites/managed
registry=/usr/local/share/nusapanel/sites
helper=/usr/local/libexec/nusapanel-site-quota-set

mount -t tmpfs -o mode=0700 tmpfs "$work"
mkdir "$work/upper" "$work/overlay-work" "$work/share" "$work/libexec"
mount -t overlay overlay -o "lowerdir=/etc,upperdir=$work/upper,workdir=$work/overlay-work" /etc
mount --bind "$work/share" /usr/local/share/nusapanel
mount --bind "$work/libexec" /usr/local/libexec
truncate -s 512M "$work/site.img"
mkfs.xfs -f -m reflink=0 "$work/site.img" >/dev/null
if mountpoint -q "$mountpoint"; then
  umount "$mountpoint"
fi
mount -o loop,uquota "$work/site.img" "$mountpoint"
install -m 0755 "$scripts/nusapanel-quota-check.sh" /usr/local/libexec/nusapanel-quota-check

printf '#!/bin/sh\nexit 42\n' > "$helper"
chmod 0755 "$helper"
if sh "$scripts/nusapanel-site-prepare-static.sh" "$site" >"$work/result" 2>&1; then
  echo "Provisioning accepted a failed quota operation" >&2
  exit 1
fi
grep -F 'completed changes were rolled back' "$work/result"
test ! -e "$mountpoint/$site"
test ! -e "$registry/$site"
if getent passwd "$site" || getent group "$site"; then
  echo "Rollback left a site identity" >&2
  exit 1
fi

install -m 0755 "$scripts/nusapanel-site-quota-set.sh" "$helper"
sh "$scripts/nusapanel-site-prepare-static.sh" "$site"
uid=$(id -u "$site")
test "$(cat "$registry/$site")" = static
test "$(stat -c %u "$mountpoint/$site/public")" = "$uid"
runuser -u nusaweb -- test -x "$mountpoint/$site/public"
if runuser -u nusaweb -- test -w "$mountpoint/$site/public"; then
  echo "The web service can write site content" >&2
  exit 1
fi
xfs_quota -x -c "quota -u -n -N -b -v $uid" "$mountpoint" | awk 'NR == 1 && $4 == 524288 {found=1} END {exit !found}'
xfs_quota -x -c "quota -u -n -N -i -v $uid" "$mountpoint" | awk 'NR == 1 && $4 == 50000 {found=1} END {exit !found}'
if sh "$scripts/nusapanel-site-prepare-static.sh" "$site" >"$work/result" 2>&1; then
  echo "Provisioning accepted a duplicate site account" >&2
  exit 1
fi
test "$(id -u "$site")" = "$uid"
test "$(cat "$registry/$site")" = static
if sh "$scripts/nusapanel-php-prepare.sh" "$site" >"$work/result" 2>&1; then
  echo "PHP preparation accepted a static site" >&2
  exit 1
fi
grep -F 'PHP is not allowed for a static site registration' "$work/result"
umount "$mountpoint"
TEST
