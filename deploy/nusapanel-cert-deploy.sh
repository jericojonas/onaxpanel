#!/bin/sh
# Certbot deploy hook: copy renewed certificates where nusaweb reads them.
set -eu

: "${RENEWED_LINEAGE:?RENEWED_LINEAGE must be set by certbot}"
name=${RENEWED_LINEAGE##*/}
case "$name" in
  ""|*[!A-Za-z0-9.-]*|.*) exit 1 ;;
esac

panel_host=$(jq -r '.panel.host // empty' /etc/nusapanel/web.json 2>/dev/null || true)

case "$name" in
  nusa-s-*)
    [ -d "/srv/nusapanel/sites/managed/$name" ] || exit 0
    target="/etc/nusapanel/tls/managed/$name"
    install -d -o root -g nusaweb -m 0750 /etc/nusapanel/tls/managed "$target"
    action=reload
    ;;
  *)
    if [ -n "$panel_host" ] && [ "$name" = "$panel_host" ]; then
      target=/etc/nusapanel/tls
    elif [ -d "/etc/nusapanel/tls/$name" ]; then
      # Additional static-site certificates listed in web.json.
      target="/etc/nusapanel/tls/$name"
    else
      exit 0
    fi
    action=restart
    ;;
esac

install -d -o root -g nusaweb -m 0750 "$target"
install -o root -g nusaweb -m 0640 "$RENEWED_LINEAGE/fullchain.pem" "$target/fullchain.pem.new"
install -o root -g nusaweb -m 0640 "$RENEWED_LINEAGE/privkey.pem" "$target/privkey.pem.new"
mv -f "$target/privkey.pem.new" "$target/privkey.pem"
mv -f "$target/fullchain.pem.new" "$target/fullchain.pem"
systemctl "$action" nusaweb
