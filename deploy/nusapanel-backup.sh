#!/bin/sh
set -eu
umask 077

state_dir=/var/lib/nusapanel-backup
dump_file="$state_dir/databases.sql"

exec 9>"$state_dir/backup.lock"
flock -n 9
trap 'rm -f -- "$dump_file"' EXIT
trap 'exit 1' HUP INT TERM

if [ -e /srv/nusapanel/sites/managed ] &&
   [ "$(findmnt -rn -M /srv/nusapanel/sites/managed -o FSTYPE 2>/dev/null || true)" != xfs ]; then
  echo "Managed site storage exists but its XFS filesystem is not mounted" >&2
  exit 1
fi

mariadb-dump --all-databases --single-transaction --quick --routines --events --triggers > "$dump_file"

# Per-site dumps allow restoring a single website database.
db_dir="$state_dir/db"
install -d -m 0700 "$db_dir"
find "$db_dir" -maxdepth 1 -type f -name '*.sql' -delete
if [ -d /usr/local/share/nusapanel/site-databases ]; then
  for registration in /usr/local/share/nusapanel/site-databases/nusa-s-*; do
    [ -f "$registration" ] || continue
    database=$(head -n 1 "$registration")
    case "$database" in
      n[0-9a-f]*) ;;
      *) continue ;;
    esac
    case "$database" in
      *[!0-9a-fn]*) continue ;;
    esac
    mariadb-dump --single-transaction --quick --routines --events --triggers "$database" > "$db_dir/$database.sql"
  done
fi
set -- \
  /srv/nusapanel/sites \
  /srv/nusapanel/panel \
  /etc/nusapanel \
  /etc/letsencrypt \
  /etc/mysql \
  /etc/passwd \
  /etc/group \
  /etc/subuid \
  /etc/subgid \
  /etc/fstab \
  /etc/php/8.3/fpm/pool.d \
  /etc/wireguard \
  /etc/ufw \
  /etc/systemd/system/nusaweb.service \
  /etc/systemd/system/nusapanel-backup.service \
  /etc/systemd/system/nusapanel-backup.timer \
  /etc/systemd/system/nusapanel-backup-alert.service \
  /etc/systemd/system/nusapanel-health.service \
  /etc/systemd/system/nusapanel-health.timer \
  /etc/systemd/system/nusapanel-health-alert.service \
  /etc/polkit-1/rules.d/50-nusapanel-service-control.rules \
  /usr/local/bin/nusaweb \
  /usr/local/sbin/nusapanel-backup \
  /usr/local/sbin/nusapanel-backup-alert \
  /usr/local/sbin/nusapanel-health \
  /var/lib/nusapanel \
  "$dump_file" \
  "$db_dir"
for optional_path in /etc/systemd/system/nusapanel-php@.service \
  /etc/systemd/system/nusapanel-agent.service \
  /etc/systemd/system/nusapanel-fpm@.service \
  /etc/systemd/system/multi-user.target.wants \
  /etc/nusapanel-fpm \
  /etc/ssh/nusapanel-sftp \
  /etc/ssh/sshd_config.d \
  /etc/tmpfiles.d/nusapanel.conf \
  /etc/letsencrypt/renewal-hooks \
  /var/backups/nusapanel \
  /usr/local/sbin/nusapanel-agent; do
  if [ -e "$optional_path" ] || [ -L "$optional_path" ]; then
    set -- "$@" "$optional_path"
  fi
done
for optional_path in /usr/local/share/nusapanel /usr/local/libexec; do
  if [ -e "$optional_path" ] || [ -L "$optional_path" ]; then
    set -- "$@" "$optional_path"
  fi
done
restic backup --exclude /etc/nusapanel/backup --exclude /var/lib/nusapanel/dns-credentials "$@"
restic forget --group-by host --keep-last 1 --keep-daily 7 --keep-weekly 4 --keep-monthly 6 --prune
touch "$state_dir/last-success"
