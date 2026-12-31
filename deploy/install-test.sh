#!/usr/bin/env bash
set -Eeuo pipefail

repo=$(cd "$(dirname "$0")/.." && pwd)
source "$repo/install.sh"

tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

SRC=$repo
install_panel_assets "$tmp"
for asset in logo.svg logo.png favicon.png apple-touch-icon.png; do
  cmp "$repo/$asset" "$tmp/$asset"
done

DOMAIN=panel.example.com
PUBLIC_IP=192.0.2.1
detect_public_ip() { :; }
certbot() { echo "unexpected certbot invocation" >&2; return 1; }

getent() { return 2; }
issue_panel_ssl
[[ $SSL_STATUS == "belum (DNS belum mengarah ke server)" ]]

getent() { printf '192.0.2.2 STREAM panel.example.com\n'; }
issue_panel_ssl
[[ $SSL_STATUS == "belum (DNS belum mengarah ke server)" ]]

getent() { return 3; }
if (issue_panel_ssl) >"$tmp/error" 2>&1; then
  echo "unexpected success on DNS lookup error" >&2
  exit 1
fi
grep -q 'DNS lookup failed' "$tmp/error"

if bash "$repo/install.sh" --domain >"$tmp/error" 2>&1; then
  echo "unexpected success with missing option value" >&2
  exit 1
fi
grep -q 'missing value for --domain' "$tmp/error"

echo "Installer tests passed"
