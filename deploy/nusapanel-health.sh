#!/bin/sh
set -eu

failed=0
fail() { echo "$*" >&2; failed=1; }

set -- nusaweb.service nusapanel-agent.service php8.3-fpm.service mariadb.service certbot.timer
[ -f /etc/wireguard/wg0.conf ] && set -- "$@" wg-quick@wg0.service
[ -f /etc/nusapanel/backup/restic.env ] && set -- "$@" nusapanel-backup.timer
for unit in "$@"; do
  systemctl is-active --quiet "$unit" || fail "Inactive service or timer: $unit"
done

for mount in / /srv/nusapanel/sites/managed; do
  usage=$(df -P "$mount" 2>/dev/null | awk 'NR == 2 { sub(/%$/, "", $5); print $5 }')
  case "$usage" in
    ""|*[!0-9]*) fail "Cannot determine filesystem usage for $mount" ;;
    *) [ "$usage" -lt 85 ] || fail "Filesystem usage of $mount is at least 85%" ;;
  esac
done
[ "$(findmnt -rn -M /srv/nusapanel/sites/managed -o FSTYPE 2>/dev/null || true)" = xfs ] ||
  fail "Managed site XFS storage is not mounted"

# Panel and static-site certificates must stay valid for at least 21 days.
for certificate in /etc/nusapanel/tls/fullchain.pem /etc/nusapanel/tls/*/fullchain.pem; do
  [ -f "$certificate" ] || continue
  openssl x509 -in "$certificate" -noout -checkend 1814400 >/dev/null 2>&1 ||
    fail "Certificate is invalid or expires within 21 days: $certificate"
done

panel_host=$(jq -r '.panel.host // empty' /etc/nusapanel/web.json)
if [ -n "$panel_host" ]; then
  status=$(curl --noproxy "*" --silent --insecure --connect-timeout 5 --max-time 15 \
    --resolve "$panel_host:443:127.0.0.1" --output /dev/null --write-out '%{http_code}' \
    "https://$panel_host/" || true)
  [ "$status" = 403 ] || fail "HTTPS panel is unavailable or not restricted on the local interface (HTTP $status)"
fi

[ "$(timedatectl show -p NTPSynchronized --value)" = yes ] || fail "System clock is not synchronized"

if [ -f /etc/nusapanel/backup/restic.env ]; then
  stamp=/var/lib/nusapanel-backup/last-success
  if [ ! -f "$stamp" ]; then
    fail "No successful backup timestamp is available"
  else
    last=$(stat -c %Y "$stamp")
    now=$(date +%s)
    if [ "$last" -gt "$now" ] || [ "$((now - last))" -gt 172800 ]; then
      fail "Last successful backup is older than 48 hours or has a future timestamp"
    fi
  fi
fi

exit "$failed"
